package ops

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type Docker struct {
	base   string
	client *http.Client
}

func NewDocker(host string) (*Docker, error) {
	u, err := url.Parse(host)
	if err != nil {
		return nil, fmt.Errorf("docker host: %w", err)
	}
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	tr := &http.Transport{MaxIdleConns: 4, IdleConnTimeout: 30 * time.Second, DialContext: dialer.DialContext}
	d := &Docker{client: &http.Client{Transport: tr}}
	switch u.Scheme {
	case "unix":
		sock := u.Path
		if sock == "" {
			return nil, errors.New("docker host: missing socket path")
		}
		tr.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
			return dialer.DialContext(ctx, "unix", sock)
		}
		d.base = "http://docker"
	case "http", "https", "tcp":
		if u.Host == "" {
			return nil, errors.New("docker host: missing address")
		}
		if u.Scheme == "tcp" {
			u.Scheme = "http"
		}
		d.base = strings.TrimRight(u.Scheme+"://"+u.Host+u.Path, "/")
	default:
		return nil, fmt.Errorf("docker host: unsupported scheme %q (use unix:// or http://)", u.Scheme)
	}
	return d, nil
}

type DockerError struct {
	Status  int
	Message string
}

func (e *DockerError) Error() string { return fmt.Sprintf("docker: %s (HTTP %d)", e.Message, e.Status) }

func (d *Docker) do(ctx context.Context, method, path string, query url.Values, body any) (*http.Response, error) {
	var r io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		r = bytes.NewReader(raw)
	}
	target := d.base + path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, target, r)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := d.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("docker API: %w", err)
	}
	if resp.StatusCode >= 400 {
		defer resp.Body.Close()
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
		var msg struct{ Message string }
		if json.Unmarshal(raw, &msg) != nil || msg.Message == "" {
			msg.Message = strings.TrimSpace(string(raw))
		}
		return nil, &DockerError{Status: resp.StatusCode, Message: msg.Message}
	}
	return resp, nil
}

func (d *Docker) call(ctx context.Context, method, path string, query url.Values, body, out any) error {
	resp, err := d.do(ctx, method, path, query, body)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if out == nil {
		_, err = io.Copy(io.Discard, resp.Body)
		return err
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

type ContainerInfo struct {
	ID           string `json:"Id"`
	Name         string
	RestartCount int
	State        struct {
		Status     string
		Running    bool
		ExitCode   int
		StartedAt  string
		FinishedAt string
		Health     *struct{ Status string }
	}
	Config struct {
		Image    string
		Hostname string
		Tty      bool
	}
	NetworkSettings struct {
		IPAddress string
		Ports     map[string][]struct{ HostIp, HostPort string }
		Networks  map[string]struct {
			IPAddress string
			Aliases   []string
		}
	}
}

func containerPath(name, suffix string) string { return "/containers/" + url.PathEscape(name) + suffix }

func (d *Docker) Inspect(ctx context.Context, name string) (*ContainerInfo, error) {
	var info ContainerInfo
	if err := d.call(ctx, http.MethodGet, containerPath(name, "/json"), nil, nil, &info); err != nil {
		return nil, err
	}
	return &info, nil
}

func (d *Docker) Restart(ctx context.Context, name string, grace time.Duration) error {
	return d.call(ctx, http.MethodPost, containerPath(name, "/restart"),
		url.Values{"t": {strconv.Itoa(int(grace.Seconds()))}}, nil, nil)
}

type ExecResult struct {
	Output   string
	Finished bool
	ExitCode int
}

const maxExecOutput = 64 << 10

func (d *Docker) Exec(ctx context.Context, name string, argv []string) (*ExecResult, error) {
	var created struct{ Id string }
	if err := d.call(ctx, http.MethodPost, containerPath(name, "/exec"), nil,
		map[string]any{"AttachStdout": true, "AttachStderr": true, "Cmd": argv}, &created); err != nil {
		return nil, err
	}
	execPath := "/exec/" + url.PathEscape(created.Id)
	resp, err := d.do(ctx, http.MethodPost, execPath+"/start", nil, map[string]any{"Detach": false, "Tty": false})
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var out bytes.Buffer
	streamErr := Demux(resp.Body, func(_ string, chunk []byte) error {
		if room := maxExecOutput - out.Len(); room > 0 {
			out.Write(chunk[:min(room, len(chunk))])
		}
		return nil
	})
	res := &ExecResult{Output: strings.ToValidUTF8(out.String(), "?")}
	if ctx.Err() != nil {
		return res, nil
	}
	if streamErr != nil {
		return nil, fmt.Errorf("read exec output: %w", streamErr)
	}
	// Docker can close the exec stream before it has recorded the exit code.
	for range 20 {
		var st struct {
			Running  bool
			ExitCode *int
		}
		if err := d.call(ctx, http.MethodGet, execPath+"/json", nil, nil, &st); err != nil {
			if ctx.Err() != nil {
				return res, nil
			}
			return nil, err
		}
		if !st.Running && st.ExitCode != nil {
			res.Finished, res.ExitCode = true, *st.ExitCode
			return res, nil
		}
		select {
		case <-ctx.Done():
			return res, nil
		case <-time.After(100 * time.Millisecond):
		}
	}
	return res, nil
}

func (d *Docker) Logs(ctx context.Context, name string, tail int, follow bool) (io.ReadCloser, error) {
	q := url.Values{"stdout": {"1"}, "stderr": {"1"}, "tail": {strconv.Itoa(tail)}}
	if follow {
		q.Set("follow", "1")
	}
	resp, err := d.do(ctx, http.MethodGet, containerPath(name, "/logs"), q, nil)
	if err != nil {
		return nil, err
	}
	return resp.Body, nil
}

// Docker multiplexes logs and exec output of containers without a TTY into frames:
// {stream, 0, 0, 0, size uint32 BE} followed by size payload bytes.
func Demux(r io.Reader, fn func(stream string, chunk []byte) error) error {
	var header [8]byte
	buf := make([]byte, 32<<10)
	for {
		if _, err := io.ReadFull(r, header[:]); err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return fmt.Errorf("frame header: %w", err)
		}
		var stream string
		switch header[0] {
		case 0, 1:
			stream = "stdout"
		case 2:
			stream = "stderr"
		default:
			return fmt.Errorf("invalid stream type %d in Docker frame header", header[0])
		}
		for left := int64(binary.BigEndian.Uint32(header[4:])); left > 0; {
			n, err := r.Read(buf[:min(left, int64(len(buf)))])
			if n > 0 {
				left -= int64(n)
				if err := fn(stream, buf[:n]); err != nil {
					return err
				}
			}
			if err != nil && left > 0 {
				if errors.Is(err, io.EOF) {
					err = io.ErrUnexpectedEOF
				}
				return fmt.Errorf("frame payload: %w", err)
			}
		}
	}
}
