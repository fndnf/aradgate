package api

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/aradgate/aradgate/internal/cli"
)

func repoRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func TestVersionParity(t *testing.T) {
	root := repoRoot(t)
	want := Version

	if cli.Version != want {
		t.Errorf("cli.Version = %q, want %q", cli.Version, want)
	}

	webRaw, err := os.ReadFile(filepath.Join(root, "web", "package.json"))
	if err != nil {
		t.Fatalf("read web/package.json: %v", err)
	}
	var webPkg struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(webRaw, &webPkg); err != nil {
		t.Fatalf("parse web/package.json: %v", err)
	}
	if webPkg.Version != want {
		t.Errorf("web/package.json version = %q, want %q", webPkg.Version, want)
	}

	cargoRaw, err := os.ReadFile(filepath.Join(root, "client", "launcher", "Cargo.toml"))
	if err != nil {
		t.Fatalf("read Cargo.toml: %v", err)
	}
	reCargo := regexp.MustCompile(`(?m)^version\s*=\s*"([^"]+)"`)
	if m := reCargo.FindStringSubmatch(string(cargoRaw)); len(m) < 2 || m[1] != want {
		t.Errorf("client/launcher/Cargo.toml version = %v, want %q", m, want)
	}

	oaRaw, err := os.ReadFile(filepath.Join(root, "docs", "openapi.yaml"))
	if err != nil {
		t.Fatalf("read docs/openapi.yaml: %v", err)
	}
	reOA := regexp.MustCompile(`(?m)^  version:\s*([0-9A-Za-z._-]+)`)
	if m := reOA.FindStringSubmatch(string(oaRaw)); len(m) < 2 || m[1] != want {
		t.Errorf("docs/openapi.yaml info.version = %v, want %q", m, want)
	}
}

func TestMarkdownLocalLinks(t *testing.T) {
	root := repoRoot(t)
	files := []string{
		filepath.Join(root, "README.md"),
		filepath.Join(root, "SECURITY.md"),
		filepath.Join(root, "skills", "aradgate", "SKILL.md"),
	}
	docMatches, err := filepath.Glob(filepath.Join(root, "docs", "*.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range docMatches {
		if filepath.Base(m) == "local-env.md" {
			continue
		}
		files = append(files, m)
	}

	reLink := regexp.MustCompile(`!?\[[^\]]*\]\(([^)]+)\)`)
	for _, file := range files {
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatalf("read %s: %v", file, err)
		}
		dir := filepath.Dir(file)
		for _, m := range reLink.FindAllStringSubmatch(string(raw), -1) {
			target := strings.TrimSpace(m[1])
			if target == "" || strings.HasPrefix(target, "#") ||
				strings.HasPrefix(target, "http://") ||
				strings.HasPrefix(target, "https://") ||
				strings.HasPrefix(target, "mailto:") {
				continue
			}
			if i := strings.IndexByte(target, '#'); i >= 0 {
				target = target[:i]
			}
			if target == "" {
				continue
			}
			resolved := filepath.Join(dir, target)
			if _, err := os.Stat(resolved); err != nil {
				t.Errorf("%s: broken relative link %q -> %s", filepath.Base(file), m[1], resolved)
			}
		}
	}
}

func TestSkillCommandsMatchCLI(t *testing.T) {
	root := repoRoot(t)
	raw, err := os.ReadFile(filepath.Join(root, "skills", "aradgate", "SKILL.md"))
	if err != nil {
		t.Fatalf("read SKILL.md: %v", err)
	}

	reCmd := regexp.MustCompile(`\baradgate\s+([a-z][a-z0-9-]*(?:\s+[a-z][a-z0-9-]*){0,2})`)
	checked := map[string]bool{}
	for _, m := range reCmd.FindAllStringSubmatch(string(raw), -1) {
		tokens := strings.Fields(m[1])
		if len(tokens) == 0 {
			continue
		}
		var path []string
		for _, tok := range tokens {
			if tok == "gm" || tok == "ops" || isKnownCLIGroupOrLeaf(path, tok) {
				path = append(path, tok)
			} else {
				break
			}
		}
		if len(path) == 0 {
			continue
		}
		key := strings.Join(path, " ")
		if checked[key] {
			continue
		}
		checked[key] = true

		helpArgs := append([]string{}, path...)
		helpArgs = append(helpArgs, "--help")
		var out, errOut bytes.Buffer
		app := &cli.App{Stdin: bytes.NewReader(nil), Stdout: &out, Stderr: &errOut, Getenv: func(string) string { return "" }}
		code := app.Run(context.Background(), helpArgs)
		if code != cli.ExitOK {
			t.Errorf("SKILL.md references `aradgate %s` but `%v` exited %d (stderr=%q)",
				key, helpArgs, code, strings.TrimSpace(errOut.String()))
		}
	}
	if len(checked) == 0 {
		t.Fatal("no aradgate commands found in SKILL.md")
	}
}

func isKnownCLIGroupOrLeaf(prefix []string, tok string) bool {
	if len(prefix) == 0 {
		switch tok {
		case "login", "logout", "status", "version", "help",
			"item", "account", "char", "cera", "mail", "bag", "event", "cdk",
			"log", "pvf", "channel", "launcher", "bot", "gm", "ops":
			return true
		}
		return false
	}
	last := prefix[len(prefix)-1]
	switch last {
	case "gm":
		switch tok {
		case "item", "account", "char", "cera", "mail", "bag", "event", "cdk":
			return true
		}
	case "ops":
		switch tok {
		case "pvf", "channel", "launcher":
			return true
		}
	case "pvf":
		return tok == "protection"
	case "cera":
		return tok == "ratio" || tok == "online-reward"
	}
	return false
}
