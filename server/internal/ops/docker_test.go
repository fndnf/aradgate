package ops

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
	"testing/iotest"
	"time"

	"github.com/aradgate/aradgate/internal/apperr"
	"github.com/aradgate/aradgate/internal/config"
	"github.com/aradgate/aradgate/internal/store/mysql"
)

func frame(stream byte, payload string) []byte {
	h := []byte{stream, 0, 0, 0, 0, 0, 0, 0}
	binary.BigEndian.PutUint32(h[4:], uint32(len(payload)))
	return append(h, payload...)
}

func TestDemux(t *testing.T) {
	big := strings.Repeat("z", 100_000)
	input := bytes.Join([][]byte{frame(1, "hello\n"), frame(2, "oops\n"), frame(1, ""), frame(1, big)}, nil)
	for name, r := range map[string]io.Reader{"whole": bytes.NewReader(input), "byte by byte": iotest.OneByteReader(bytes.NewReader(input))} {
		got := map[string]string{}
		if err := Demux(r, func(s string, b []byte) error { got[s] += string(b); return nil }); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got["stdout"] != "hello\n"+big || got["stderr"] != "oops\n" {
			t.Fatalf("%s: wrong output", name)
		}
	}
	for _, bad := range [][]byte{input[:3], input[:10], []byte("plain text log line")} {
		if err := Demux(bytes.NewReader(bad), func(string, []byte) error { return nil }); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestLogLines(t *testing.T) {
	collect := func(raw []byte, tty bool) (out []LogLine) {
		t.Helper()
		s := &LogStream{body: io.NopCloser(bytes.NewReader(raw)), tty: tty}
		if err := s.Each(func(l LogLine) error { out = append(out, l); return nil }); err != nil {
			t.Fatal(err)
		}
		return out
	}
	got := collect(bytes.Join([][]byte{frame(1, "one\r\ntw"), frame(2, "err\n"), frame(1, "o\n\nbad\xff"), frame(1, " tail")}, nil), false)
	want := []LogLine{{"stdout", "one"}, {"stderr", "err"}, {"stdout", "two"}, {"stdout", ""}, {"stdout", "bad\uFFFD tail"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %q", got)
	}
	if got := collect([]byte("a\r\nb"), true); !reflect.DeepEqual(got, []LogLine{{"stdout", "a"}, {"stdout", "b"}}) {
		t.Errorf("tty: got %q", got)
	}
	if got := collect(frame(1, strings.Repeat("x", 3*maxLogLine)), false); len(got) != 3 {
		t.Errorf("endless line split into %d", len(got))
	}
}

type fakeDocker struct {
	mu        sync.Mutex
	running   bool
	exitCode  int
	hang      bool
	execCmd   []string
	restarted string
}

func (f *fakeDocker) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch r.Method + " " + r.URL.Path {
	case "GET /containers/dnf70/json":
		fmt.Fprintf(w, `{"Id":"abc","Name":"/dnf70","State":{"Status":"running","Running":%v},"Config":{"Image":"dnf:70","Tty":false},
			"NetworkSettings":{"Ports":{"3306/tcp":[{"HostIp":"0.0.0.0","HostPort":"12206"}],"7001/tcp":null},"Networks":{"game":{"IPAddress":"198.51.100.2","Aliases":["dnf"]}}}}`, f.running)
	case "POST /containers/dnf70/exec":
		var body struct{ Cmd []string }
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.execCmd = body.Cmd
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, `{"Id":"e1"}`)
	case "POST /exec/e1/start":
		_, _ = w.Write(frame(1, "restarting\n"))
		if f.hang {
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		}
	case "GET /exec/e1/json":
		fmt.Fprintf(w, `{"Running":false,"ExitCode":%d}`, f.exitCode)
	case "POST /containers/dnf70/restart":
		f.restarted = r.URL.Query().Get("t")
		w.WriteHeader(http.StatusNoContent)
	case "GET /containers/dnf70/logs":
		_, _ = w.Write(append(frame(1, "tail="+r.URL.Query().Get("tail")+"\n"), frame(2, "err\n")...))
	default:
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"message":"No such container"}`)
	}
}

func newChannel(t *testing.T, host string, mutate func(*config.Config)) *Channel {
	t.Helper()
	cfg := config.Config{DockerHost: host, DockerContainer: "dnf70", RestartMode: "exec", RestartCmd: "./restart.sh 'pve'",
		MySQLHost: "127.0.0.1", MySQLPort: 1, MySQLUser: "game"}
	if mutate != nil {
		mutate(&cfg)
	}
	db, err := mysql.Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return NewChannel(cfg, db)
}

func TestChannelRestart(t *testing.T) {
	f := &fakeDocker{running: true}
	srv := httptest.NewServer(f)
	defer srv.Close()
	ctx := context.Background()
	c := newChannel(t, srv.URL, nil)

	res, err := c.Restart(ctx, "")
	if err != nil || !res.Completed || res.Mode != "exec" || res.Output != "restarting\n" {
		t.Fatalf("%+v %v", res, err)
	}
	if want := []string{"/bin/sh", "-c", "./restart.sh 'pve'"}; !reflect.DeepEqual(f.execCmd, want) || f.restarted != "" {
		t.Fatalf("exec %q, restarted %q", f.execCmd, f.restarted)
	}
	f.exitCode = 3
	if _, err = c.Restart(ctx, ""); apperr.Code(err) != "RESTART_COMMAND_FAILED" {
		t.Fatalf("got %v", err)
	}
	f.exitCode = 0
	if res, err := c.Restart(ctx, "restart"); err != nil || !res.Completed || f.restarted != "30" {
		t.Fatalf("%+v %v", res, err)
	}
	if _, err := c.Restart(ctx, "nuke"); apperr.Code(err) != "INVALID_RESTART_MODE" {
		t.Fatalf("got %v", err)
	}

	f.hang = true
	c.execTimeout = 200 * time.Millisecond
	if res, err := c.Restart(ctx, ""); err != nil || res.Completed || len(res.Warnings) == 0 || res.Output != "restarting\n" {
		t.Fatalf("command in foreground: %+v %v", res, err)
	}

	f.mu.Lock()
	f.running = false
	f.mu.Unlock()
	if _, err := c.Restart(ctx, "exec"); apperr.Code(err) != "CONTAINER_NOT_RUNNING" {
		t.Fatalf("got %v", err)
	}
	if _, err := newChannel(t, srv.URL, func(c *config.Config) { c.RestartCmd = "" }).Restart(ctx, ""); apperr.Code(err) != "RESTART_NOT_CONFIGURED" {
		t.Fatalf("got %v", err)
	}
	if _, err := newChannel(t, srv.URL, func(c *config.Config) { c.DockerContainer = "../info" }).Restart(ctx, ""); apperr.Code(err) != "CONTAINER_NOT_FOUND" {
		t.Fatalf("got %v", err)
	}
}

func TestChannelStatusTopology(t *testing.T) {
	srv := httptest.NewServer(&fakeDocker{running: true})
	defer srv.Close()
	for _, tc := range []struct {
		host string
		port int
		want string
	}{
		{"127.0.0.1", 12206, "same_container"}, {"dnf", 1, "same_container"}, {"127.0.0.1", 1, "external"},
	} {
		c := newChannel(t, srv.URL, func(c *config.Config) { c.MySQLHost, c.MySQLPort = tc.host, tc.port })
		st := c.Status(context.Background())
		if st.Topology.Mode != tc.want || !st.Container.Running {
			t.Errorf("%s:%d: %+v", tc.host, tc.port, st)
		}
		if st.Database.Connected || st.Database.Error == "" {
			t.Errorf("unreachable database reported as %+v", st.Database)
		}
	}
	st := newChannel(t, "unix:///nonexistent/docker.sock", nil).Status(context.Background())
	if st.Container.Available || st.Container.Error == "" || st.Topology.Mode != "unknown" {
		t.Errorf("docker down: %+v", st)
	}
	if st := newChannel(t, "ftp://x", nil).Status(context.Background()); st.Container.Error == "" {
		t.Errorf("invalid docker host: %+v", st)
	}
}

func shortSocketPath(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "ag")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return filepath.Join(dir, "d.sock")
}

func TestDockerOverUnixSocket(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix sockets")
	}
	sock := shortSocketPath(t)
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(&fakeDocker{running: true})
	srv.Listener = l
	srv.Start()
	defer srv.Close()
	s, err := newChannel(t, "unix://"+sock, nil).Logs(context.Background(), 50, false)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var got []LogLine
	if err := s.Each(func(l LogLine) error { got = append(got, l); return nil }); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, []LogLine{{"stdout", "tail=50"}, {"stderr", "err"}}) {
		t.Fatalf("got %v", got)
	}
}
