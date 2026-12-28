package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"
)

var Version = "1.1.0"

const (
	ExitOK           = 0
	ExitError        = 1
	ExitUsage        = 2
	ExitAuth         = 3
	ExitOnline       = 4
	ExitNeedsConfirm = 5
)

type App struct {
	Stdin          io.Reader
	Stdout, Stderr io.Writer
	Getenv         func(string) string
	HTTP           *http.Client
	OpenBrowser    func(url string) error
	Sleep          func(context.Context, time.Duration) error
}

func Main() int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	a := &App{
		Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr, Getenv: os.Getenv,
		HTTP: newHTTPClient(), OpenBrowser: openBrowser, Sleep: sleep,
	}
	return a.Run(ctx, os.Args[1:])
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

type Error struct {
	Exit    int
	Code    string
	Message string
	Hint    string
	Status  int
	Details json.RawMessage
}

func (e *Error) Error() string { return e.Message }

func usagef(format string, args ...any) *Error {
	return &Error{Exit: ExitUsage, Code: "USAGE", Message: fmt.Sprintf(format, args...)}
}

type globals struct {
	JSON, DryRun, Yes, ForceOnline bool
	Profile, URL, Token            string
	profileSet                     bool
}

func (g *globals) bind(fs *flag.FlagSet) {
	fs.BoolVar(&g.JSON, "json", g.JSON, "print pure JSON to stdout; diagnostics go to stderr")
	fs.BoolVar(&g.DryRun, "dry-run", g.DryRun, "preview a write without executing it")
	fs.BoolVar(&g.Yes, "yes", g.Yes, "confirm a destructive or wide-reaching command")
	fs.BoolVar(&g.ForceOnline, "force-online", g.ForceOnline, "bypass online write protection (requires --yes)")
	fs.StringVar(&g.URL, "url", g.URL, "server `URL` (env ARADGATE_URL)")
	fs.StringVar(&g.Token, "token", g.Token, "API `token` (env ARADGATE_TOKEN)")
	fs.Func("profile", "server profile `name` (default \"default\")", func(s string) error {
		if strings.TrimSpace(s) == "" {
			return errors.New("must not be empty")
		}
		g.Profile, g.profileSet = s, true
		return nil
	})
}

func isGlobalFlag(name string) bool {
	return slices.Contains([]string{"json", "dry-run", "yes", "force-online", "url", "token", "profile"}, name)
}

type runFunc func(*call) error

type command struct {
	name, args, summary string
	min, max            int
	subs                []*command
	setup               func(*flag.FlagSet) runFunc
}

func group(name, summary string, subs ...*command) *command {
	return &command{name: name, summary: summary, subs: subs}
}

func leaf(name, args, summary string, setup func(*flag.FlagSet) runFunc) *command {
	c := &command{name: name, args: args, summary: summary, setup: setup}
	for _, a := range strings.Fields(args) {
		if strings.HasPrefix(a, "<") {
			c.min++
		}
		c.max++
	}
	if strings.HasSuffix(args, "...") {
		c.max = -1
	}
	return c
}

func plain(run runFunc) func(*flag.FlagSet) runFunc {
	return func(*flag.FlagSet) runFunc { return run }
}

func commandTree() *command {
	gmGroups := func() []*command {
		return []*command{itemCommands(), accountCommands(), charCommands(), ceraCommands(), mailCommands(), bagCommands(), eventCommands(), cdkCommands()}
	}
	opsGroups := func() []*command { return []*command{pvfCommands(), channelCommands(), launcherCommands()} }
	return group("aradgate", "manage an AradGate server", slices.Concat([]*command{
		loginCommand(), logoutCommand(), statusCommand(),
	}, gmGroups(), []*command{logCommands()}, opsGroups(), []*command{
		botCommands(),
		group("gm", "all game master commands", gmGroups()...),
		group("ops", "all server operation commands", opsGroups()...),
		leaf("version", "", "print the CLI version", plain(func(c *call) error {
			if !c.g.JSON {
				_, err := fmt.Fprintf(c.app.Stdout, "aradgate %s\n", Version)
				return err
			}
			return c.printValue(map[string]any{"version": Version, "os": runtime.GOOS, "arch": runtime.GOARCH})
		})),
	})...)
}

type call struct {
	app  *App
	ctx  context.Context
	g    *globals
	fs   *flag.FlagSet
	args []string
	conn *connection
}

func (c *call) isSet(names ...string) bool {
	found := false
	c.fs.Visit(func(f *flag.Flag) { found = found || slices.Contains(names, f.Name) })
	return found
}

func (c *call) id(i int, name string) (int64, error) {
	n, err := strconv.ParseInt(c.args[i], 10, 64)
	if err != nil || n <= 0 {
		return 0, usagef("%s must be a positive integer, got %q", name, c.args[i])
	}
	return n, nil
}

func (c *call) notef(format string, args ...any) {
	fmt.Fprintln(c.app.Stderr, stripTerminalControls(fmt.Sprintf(format, args...)))
}

func (a *App) Run(ctx context.Context, args []string) int {
	g := &globals{Profile: defaultProfile}
	err := a.dispatch(ctx, g, args)
	if err == nil {
		return ExitOK
	}
	var e *Error
	if !errors.As(err, &e) {
		e = &Error{Exit: ExitError, Code: "ERROR", Message: err.Error()}
		if ctx.Err() != nil {
			e.Code, e.Message = "INTERRUPTED", "interrupted"
		}
	}
	if g.JSON || slices.Contains(args, "--json") {
		body := map[string]any{"code": e.Code, "message": e.Message}
		if e.Hint != "" {
			body["hint"] = e.Hint
		}
		if e.Status != 0 {
			body["http_status"] = e.Status
		}
		if len(e.Details) > 0 {
			body["details"] = e.Details
		}
		raw, _ := marshal(map[string]any{"error": body, "exit_code": e.Exit})
		fmt.Fprintf(a.Stderr, "%s\n", raw)
		return e.Exit
	}
	msg := stripTerminalControls(e.Message)
	if e.Status != 0 {
		msg += fmt.Sprintf(" (%s, HTTP %d)", stripTerminalControls(e.Code), e.Status)
	}
	fmt.Fprintln(a.Stderr, "error: "+msg)
	if len(e.Details) > 0 {
		fmt.Fprintln(a.Stderr, "details: "+stripTerminalControls(string(e.Details)))
	}
	if e.Hint != "" {
		fmt.Fprintln(a.Stderr, "hint: "+stripTerminalControls(e.Hint))
	}
	return e.Exit
}

func newFlagSet(g *globals) *flag.FlagSet {
	fs := flag.NewFlagSet("aradgate", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Usage = func() {}
	g.bind(fs)
	return fs
}

func (a *App) dispatch(ctx context.Context, g *globals, args []string) error {
	node, path := commandTree(), "aradgate"
	if len(args) == 0 {
		a.help(a.Stdout, node, path)
		return nil
	}
	if args[0] == "--version" {
		args = append([]string{"version"}, args[1:]...)
	}
	if args[0] == "--help-all" || (args[0] == "help" && len(args) == 2 && (args[1] == "--all" || args[1] == "all")) {
		a.helpAll(a.Stdout, node, path)
		return nil
	}
	for node.setup == nil {
		fs := newFlagSet(g)
		if err := fs.Parse(args); errors.Is(err, flag.ErrHelp) {
			a.help(a.Stdout, node, path)
			return nil
		} else if err != nil {
			return withHelpHint(usagef("%v", err), path)
		}
		rest := fs.Args()
		if len(rest) == 0 {
			return withHelpHint(usagef("%s needs a subcommand", path), path)
		}
		if rest[0] == "help" {
			args = append(slices.Clone(rest[1:]), "--help")
			continue
		}
		i := slices.IndexFunc(node.subs, func(s *command) bool { return s.name == rest[0] })
		if i < 0 {
			return withHelpHint(usagef("unknown command %q", path+" "+rest[0]), path)
		}
		node, path, args = node.subs[i], path+" "+rest[0], rest[1:]
	}

	fs := newFlagSet(g)
	run := node.setup(fs)
	positional, err := parseMixed(fs, args)
	if errors.Is(err, flag.ErrHelp) {
		a.help(a.Stdout, node, path)
		return nil
	}
	if err != nil {
		return withHelpHint(usagef("%v", err), path)
	}
	if len(positional) < node.min || (node.max >= 0 && len(positional) > node.max) {
		return withHelpHint(usagef("usage: %s", synopsis(node, path)), path)
	}
	return run(&call{app: a, ctx: ctx, g: g, fs: fs, args: positional})
}

func withHelpHint(e *Error, path string) *Error {
	e.Hint = "see: " + path + " --help"
	return e
}

func parseMixed(fs *flag.FlagSet, args []string) ([]string, error) {
	var positional []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		rest := fs.Args()
		if len(rest) == 0 {
			return positional, nil
		}
		if n := len(args) - len(rest); n > 0 && args[n-1] == "--" {
			return append(positional, rest...), nil
		}
		positional, args = append(positional, rest[0]), rest[1:]
	}
}

func synopsis(node *command, path string) string {
	s := path
	if node.args != "" {
		s += " " + node.args
	}
	return s + " [flags]"
}

func (a *App) help(w io.Writer, node *command, path string) {
	fmt.Fprintf(w, "%s — %s\n\n", path, node.summary)
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fs := newFlagSet(&globals{})
	if node.setup == nil {
		fmt.Fprintf(tw, "Commands:\n")
		for _, s := range node.subs {
			names := make([]string, len(s.subs))
			for i, sub := range s.subs {
				names[i] = sub.name
			}
			detail := s.summary
			if len(names) > 0 {
				detail += ": " + strings.Join(names, ", ")
			} else if s.setup != nil {
				if flags := leafFlagNames(s); len(flags) > 0 {
					detail += "  [" + strings.Join(flags, " ") + "]"
				}
			}
			fmt.Fprintf(tw, "  %s\t%s\n", strings.TrimSpace(s.name+" "+s.args), detail)
		}
	} else {
		fmt.Fprintf(tw, "Usage: %s\n", synopsis(node, path))
		node.setup(fs)
	}
	printFlags := func(title string, global bool) {
		header := false
		fs.VisitAll(func(f *flag.Flag) {
			if isGlobalFlag(f.Name) != global {
				return
			}
			if !header {
				fmt.Fprintf(tw, "\n%s:\n", title)
				header = true
			}
			arg, usage := flag.UnquoteUsage(f)
			if f.DefValue != "" && f.DefValue != "0" && f.DefValue != "false" {
				usage += " (default " + f.DefValue + ")"
			}
			fmt.Fprintf(tw, "  %s\t%s\n", strings.TrimSpace("--"+f.Name+" "+arg), usage)
		})
	}
	printFlags("Flags", false)
	printFlags("Global flags", true)
	if path == "aradgate" {
		fmt.Fprint(tw, "\nTip:\n  Run `aradgate help --all` to print every subcommand and flag in one shot.\n")
		fmt.Fprint(tw, "\nExit codes:\n  0 success  1 error  2 usage  3 not authenticated  4 character online  5 needs --yes\n")
	}
	_ = tw.Flush()
}

func leafFlagNames(node *command) []string {
	if node.setup == nil {
		return nil
	}
	fs := newFlagSet(&globals{})
	node.setup(fs)
	var names []string
	fs.VisitAll(func(f *flag.Flag) {
		if !isGlobalFlag(f.Name) {
			names = append(names, "--"+f.Name)
		}
	})
	return names
}

func (a *App) helpAll(w io.Writer, root *command, path string) {
	fmt.Fprintf(w, "%s %s — complete command reference\n\n", path, Version)
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	var walk func(n *command, p string)
	walk = func(n *command, p string) {
		for _, s := range n.subs {
			if n == root && (s.name == "gm" || s.name == "ops") {
				continue
			}
			sp := p + " " + s.name
			if s.setup != nil {
				sig := sp
				if s.args != "" {
					sig += " " + s.args
				}
				detail := s.summary
				if flags := leafFlagNames(s); len(flags) > 0 {
					detail += "  [" + strings.Join(flags, " ") + "]"
				}
				fmt.Fprintf(tw, "  %s\t%s\n", sig, detail)
			} else {
				walk(s, sp)
			}
		}
	}
	walk(root, path)
	fmt.Fprint(tw, "\nAliases:\n  aradgate gm <item|account|char|cera|mail|bag|event|cdk> ...\n  aradgate ops <pvf|channel|launcher> ...\n")
	fmt.Fprint(tw, "\nGlobal flags (any position):\n  --json  --dry-run  --yes  --force-online  --profile <name>  --url <URL>  --token <token>\n")
	fmt.Fprint(tw, "\nExit codes:\n  0 success  1 error  2 usage  3 not authenticated  4 character online  5 needs --yes\n")
	_ = tw.Flush()
}
