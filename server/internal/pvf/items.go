package pvf

import (
	"context"
	"path"
	"sort"
	"strings"
	"unicode"

	"golang.org/x/text/width"
)

const (
	CategoryEquipment     = "equipment"
	CategoryAvatar        = "avatar"
	CategoryCreature      = "creature"
	CategoryCreatureEquip = "creature_equip"
	CategoryStackable     = "stackable"
	CategorySpecies       = "creature_species"

	SubCategoryEgg = "egg"
	subCategoryPet = "pet"
)

var Categories = []string{CategoryEquipment, CategoryAvatar, CategoryCreature, CategoryCreatureEquip, CategoryStackable, CategorySpecies}

type Item struct {
	ItemID      int64  `json:"item_id"`
	Name        string `json:"name"`
	Category    string `json:"category"`
	SubCategory string `json:"sub_category"`
	Rarity      int64  `json:"rarity"`
	Level       int64  `json:"level"`
	PVFPath     string `json:"pvf_path"`
}

type itemList struct{ file, category string }

func itemLists(a *Archive) []itemList {
	lists := []itemList{
		{"equipment/equipment.lst", CategoryEquipment},
		{"stackable/stackable.lst", CategoryStackable},
		{"creature/creature.lst", CategorySpecies},
	}
	var petEquipLists []string
	for name := range a.files {
		if strings.HasPrefix(name, "creature/") && strings.HasSuffix(name, ".lst") &&
			(strings.Contains(name, "equip") || strings.Contains(name, "artifact")) {
			petEquipLists = append(petEquipLists, name)
		}
	}
	sort.Strings(petEquipLists)
	for _, name := range petEquipLists {
		lists = append(lists, itemList{name, CategoryCreatureEquip})
	}
	return lists
}

func ReadItems(ctx context.Context, a *Archive, progress func(done, total int)) ([]Item, error) {
	raw, err := a.ReadFile("stringtable.bin")
	if err != nil {
		return nil, err
	}
	st, err := parseStringTable(raw)
	if err != nil {
		return nil, err
	}
	type listed struct {
		itemList
		entries map[uint32]string
	}
	var lists []listed
	total := 0
	for _, l := range itemLists(a) {
		if !a.Has(l.file) {
			continue
		}
		raw, err := a.ReadFile(l.file)
		if err != nil {
			return nil, err
		}
		entries := parseList(raw, st)
		lists = append(lists, listed{l, entries})
		total += len(entries)
	}
	if total == 0 {
		return nil, formatError("the archive contains no item lists")
	}
	progress(0, total)
	resolver := &scriptReader{st: st, links: loadLinks(a, st), labels: map[uint32]string{}}
	type key struct {
		category string
		id       int64
	}
	items := make([]Item, 0, total)
	seen := make(map[key]bool, total)
	done := 0
	for _, l := range lists {
		for id, rel := range l.entries {
			if done++; done%512 == 0 {
				if err := ctx.Err(); err != nil {
					return nil, err
				}
				progress(done, total)
			}
			file := cleanPath(path.Join(path.Dir(l.file), strings.ReplaceAll(rel, `\`, "/")))
			raw, err := a.ReadFile(file)
			if err != nil {
				continue
			}
			it := resolver.item(raw, l.category, file)
			it.ItemID = int64(id)
			if k := (key{it.Category, it.ItemID}); !seen[k] {
				seen[k] = true
				items = append(items, it)
			}
		}
	}
	progress(done, total)
	sort.Slice(items, func(i, j int) bool {
		if items[i].Category != items[j].Category {
			return items[i].Category < items[j].Category
		}
		return items[i].ItemID < items[j].ItemID
	})
	return items, nil
}

type scriptReader struct {
	st     *stringTable
	links  links
	labels map[uint32]string
}

func (r *scriptReader) label(i uint32) string {
	s, ok := r.labels[i]
	if !ok {
		s = strings.ToLower(r.st.text(i))
		r.labels[i] = s
	}
	return s
}

func (r *scriptReader) value(tokens []token) string {
	if len(tokens) == 0 {
		return ""
	}
	switch tokens[0].tag {
	case tagCommand, tagString, tagEnd:
		return cleanName(r.st.text(tokens[0].val))
	case tagLinkFile:
		if len(tokens) > 1 && tokens[1].tag == tagLinkKey {
			return cleanName(r.links.text(tokens[0].val, r.st.text(tokens[1].val)))
		}
	}
	return ""
}

func (r *scriptReader) item(raw []byte, category, file string) Item {
	it := Item{Category: category, PVFPath: file}
	var kind, altName string
	hatches := false
	seen := map[string]bool{}
	tokens, _ := parseScript(raw)
	for i, t := range tokens {
		if t.tag != tagLabel {
			continue
		}
		name := r.label(t.val)
		if seen[name] {
			continue
		}
		seen[name] = true
		next := tokens[i+1:]
		number := func() int64 {
			if len(next) > 0 && (next[0].tag == tagInt || next[0].tag == tagFloat) {
				return next[0].int()
			}
			return 0
		}
		switch name {
		case "[name]":
			it.Name = r.value(next)
		case "[name2]":
			altName = r.value(next)
		case "[rarity]":
			it.Rarity = number()
		case "[minimum level]":
			it.Level = number()
		case "[output index]":
			hatches = true
		case "[equipment type]", "[stackable type]":
			kind = strings.Trim(strings.ToLower(r.value(next)), "[] ")
		}
	}
	if it.Name == "" && !strings.HasPrefix(altName, "name2_") {
		it.Name = altName
	}
	if it.Name == "" {
		it.Name = strings.TrimSuffix(path.Base(file), path.Ext(file))
	}
	it.SubCategory = kind
	if category == CategoryEquipment {
		it.Category, it.SubCategory = classifyEquipment(kind, file, hatches)
	}
	return it
}

func classifyEquipment(kind, file string, hatches bool) (category, sub string) {
	dir := path.Dir(file)
	switch {
	case kind == "creature" || kind == "" && strings.HasPrefix(dir, "equipment/creature") && !strings.Contains(dir, "artifact"):
		if hatches {
			return CategoryCreature, SubCategoryEgg
		}
		return CategoryCreature, subCategoryPet
	case strings.HasPrefix(kind, "artifact") || kind == "" && strings.Contains(dir, "artifact"):
		return CategoryCreatureEquip, kind
	case strings.HasSuffix(kind, " avatar"):
		return CategoryAvatar, strings.TrimSuffix(kind, " avatar")
	case kind == "" && strings.Contains(dir, "avatar"):
		return CategoryAvatar, path.Base(dir)
	case kind == "":
		return CategoryEquipment, path.Base(dir)
	default:
		return CategoryEquipment, kind
	}
}

func cleanName(s string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s))
}

var t2s = func() map[rune]rune {
	m := make(map[rune]rune, len(cldrHantHansPairs)/6)
	var from rune
	for _, r := range cldrHantHansPairs {
		if from == 0 {
			from = r
			continue
		}
		m[from], from = r, 0
	}
	return m
}()

func Normalize(s string) string {
	return strings.Map(func(r rune) rune {
		if to, ok := t2s[r]; ok {
			r = to
		}
		r = unicode.ToLower(r)
		if unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r) || r == '+' {
			return r
		}
		return -1
	}, width.Fold.String(s))
}
