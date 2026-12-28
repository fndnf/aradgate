package ops

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/aradgate/aradgate/internal/apperr"
	"github.com/aradgate/aradgate/internal/config"
	"github.com/aradgate/aradgate/internal/store/mysql"
)

const (
	RestartModeExec    = "exec"
	RestartModeRestart = "restart"

	inspectTimeout = 5 * time.Second
	execTimeout    = 60 * time.Second
	restartGrace   = 30 * time.Second
	maxLogLine     = 16 << 10
)

type Channel struct {
	docker      *Docker
	dockerErr   error
	db          *mysql.Store
	container   string
	restartMode string
	restartCmd  string
	mysqlHost   string
	mysqlPort   int
	execTimeout time.Duration
}

func NewChannel(cfg config.Config, db *mysql.Store) *Channel {
	d, err := NewDocker(cfg.DockerHost)
	return &Channel{
		docker: d, dockerErr: err, db: db, container: cfg.DockerContainer,
		restartMode: cfg.RestartMode, restartCmd: cfg.RestartCmd,
		mysqlHost: cfg.MySQLHost, mysqlPort: cfg.MySQLPort, execTimeout: execTimeout,
	}
}

type ContainerStatus struct {
	Name         string `json:"name"`
	Available    bool   `json:"available"`
	Running      bool   `json:"running"`
	Status       string `json:"status"`
	Health       string `json:"health,omitempty"`
	Image        string `json:"image,omitempty"`
	StartedAt    string `json:"started_at,omitempty"`
	FinishedAt   string `json:"finished_at,omitempty"`
	ExitCode     int    `json:"exit_code"`
	RestartCount int    `json:"restart_count"`
	Error        string `json:"error,omitempty"`
}

type DatabaseStatus struct {
	Connected bool    `json:"connected"`
	Host      string  `json:"host"`
	Port      int     `json:"port"`
	LatencyMS float64 `json:"latency_ms"`
	Error     string  `json:"error,omitempty"`
}

type Topology struct {
	Mode                 string `json:"mode"`
	RestartMode          string `json:"restart_mode"`
	RestartCmdConfigured bool   `json:"restart_cmd_configured"`
}

type ChannelStatus struct {
	Container ContainerStatus `json:"container"`
	Database  DatabaseStatus  `json:"database"`
	Topology  Topology        `json:"topology"`
}

func (c *Channel) Status(ctx context.Context) *ChannelStatus {
	ctx, cancel := context.WithTimeout(ctx, inspectTimeout)
	defer cancel()
	st := &ChannelStatus{
		Container: ContainerStatus{Name: c.container, Status: "unknown"},
		Database:  DatabaseStatus{Host: c.mysqlHost, Port: c.mysqlPort},
		Topology:  Topology{Mode: "unknown", RestartMode: c.restartMode, RestartCmdConfigured: c.restartCmd != ""},
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		latency, err := c.db.Ping(ctx)
		if err != nil {
			st.Database.Error = err.Error()
			return
		}
		st.Database.Connected = true
		st.Database.LatencyMS = float64(latency.Microseconds()) / 1000
	}()
	info, err := c.inspect(ctx)
	if err != nil {
		st.Container.Error = err.Error()
		if isDockerNotFound(err) {
			st.Container.Status = "not_found"
		}
	} else {
		s := &st.Container
		s.Available, s.Running, s.Status = true, info.State.Running, info.State.Status
		s.Image, s.StartedAt, s.FinishedAt = info.Config.Image, info.State.StartedAt, info.State.FinishedAt
		s.ExitCode, s.RestartCount = info.State.ExitCode, info.RestartCount
		if info.State.Health != nil {
			s.Health = info.State.Health.Status
		}
		st.Topology.Mode = "external"
		if c.databaseInside(info) {
			st.Topology.Mode = "same_container"
		}
	}
	<-done
	return st
}

func (c *Channel) inspect(ctx context.Context) (*ContainerInfo, error) {
	if c.dockerErr != nil {
		return nil, c.dockerErr
	}
	return c.docker.Inspect(ctx, c.container)
}

func isDockerNotFound(err error) bool {
	var de *DockerError
	return errors.As(err, &de) && de.Status == http.StatusNotFound
}

func (c *Channel) databaseInside(info *ContainerInfo) bool {
	host := strings.ToLower(c.mysqlHost)
	names := []string{strings.TrimPrefix(info.Name, "/"), c.container, info.Config.Hostname, info.NetworkSettings.IPAddress}
	for _, n := range info.NetworkSettings.Networks {
		names = append(append(names, n.IPAddress), n.Aliases...)
	}
	if slices.ContainsFunc(names, func(n string) bool { return n != "" && strings.EqualFold(n, host) }) {
		return true
	}
	ip := net.ParseIP(host)
	viaHost := host == "host.docker.internal" || host == "localhost" || (ip != nil && ip.IsLoopback())
	if !viaHost {
		return false
	}
	for _, bindings := range info.NetworkSettings.Ports {
		for _, b := range bindings {
			if b.HostPort == strconv.Itoa(c.mysqlPort) {
				return true
			}
		}
	}
	return false
}

func (c *Channel) dockerFailure(err error) error {
	var de *DockerError
	switch {
	case isDockerNotFound(err):
		return apperr.New(404, "CONTAINER_NOT_FOUND", "the game container "+strconv.Quote(c.container)+" does not exist").Wrap(err)
	case errors.As(err, &de):
		return apperr.New(502, "DOCKER_ERROR", de.Message).Wrap(err)
	default:
		return apperr.New(503, "DOCKER_UNAVAILABLE", "the Docker Engine API is unreachable").Wrap(err)
	}
}

type RestartResult struct {
	Mode      string   `json:"mode"`
	Completed bool     `json:"completed"`
	ExitCode  int      `json:"exit_code"`
	Output    string   `json:"output,omitempty"`
	Warnings  []string `json:"warnings"`
}

func (c *Channel) resolveMode(mode string) (string, error) {
	if mode == "" {
		mode = c.restartMode
	}
	if mode != RestartModeExec && mode != RestartModeRestart {
		return "", apperr.New(400, "INVALID_RESTART_MODE", `restart mode must be "exec" or "restart"`)
	}
	if mode == RestartModeExec && strings.TrimSpace(c.restartCmd) == "" {
		return "", apperr.New(409, "RESTART_NOT_CONFIGURED", "set ARADGATE_CHANNEL_RESTART_CMD to use exec mode")
	}
	return mode, nil
}

func (c *Channel) PlanRestart(ctx context.Context, mode string) (string, []string, error) {
	mode, err := c.resolveMode(mode)
	if err != nil {
		return "", nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, inspectTimeout)
	defer cancel()
	info, err := c.inspect(ctx)
	if err != nil {
		return "", nil, c.dockerFailure(err)
	}
	warnings := []string{}
	if mode == RestartModeExec && !info.State.Running {
		return "", nil, apperr.New(409, "CONTAINER_NOT_RUNNING", "the game container is not running; use restart mode to start it")
	}
	if mode == RestartModeRestart && c.databaseInside(info) {
		warnings = append(warnings, "MySQL runs in the game container and goes down during the restart")
	}
	return mode, warnings, nil
}

func (c *Channel) Restart(ctx context.Context, mode string) (*RestartResult, error) {
	mode, warnings, err := c.PlanRestart(ctx, mode)
	if err != nil {
		return nil, err
	}
	res := &RestartResult{Mode: mode, Warnings: warnings}
	if mode == RestartModeRestart {
		ctx, cancel := context.WithTimeout(ctx, restartGrace+execTimeout)
		defer cancel()
		if err := c.docker.Restart(ctx, c.container, restartGrace); err != nil {
			return nil, c.dockerFailure(err)
		}
		res.Completed = true
		return res, nil
	}
	ctx, cancel := context.WithTimeout(ctx, c.execTimeout)
	defer cancel()
	out, err := c.docker.Exec(ctx, c.container, []string{"/bin/sh", "-c", c.restartCmd})
	if err != nil {
		return nil, c.dockerFailure(err)
	}
	res.Completed, res.ExitCode, res.Output = out.Finished, out.ExitCode, out.Output
	if !out.Finished {
		res.Warnings = append(res.Warnings, "the restart command is still running in the container; follow the channel log")
	}
	if out.ExitCode != 0 {
		return nil, apperr.New(502, "RESTART_COMMAND_FAILED", "the restart command failed").
			With(map[string]any{"exit_code": out.ExitCode, "output": out.Output})
	}
	return res, nil
}

type LogLine struct {
	Stream string `json:"stream"`
	Line   string `json:"line"`
}

type LogStream struct {
	body io.ReadCloser
	tty  bool
}

func (l *LogStream) Close() error { return l.body.Close() }

func (c *Channel) Logs(ctx context.Context, tail int, follow bool) (*LogStream, error) {
	info, err := c.inspect(ctx)
	if err != nil {
		return nil, c.dockerFailure(err)
	}
	body, err := c.docker.Logs(ctx, c.container, tail, follow)
	if err != nil {
		return nil, c.dockerFailure(err)
	}
	return &LogStream{body: body, tty: info.Config.Tty}, nil
}

func (l *LogStream) Each(fn func(LogLine) error) error {
	pending := map[string]*bytes.Buffer{"stdout": {}, "stderr": {}}
	emit := func(stream string, line []byte) error {
		return fn(LogLine{Stream: stream, Line: strings.ToValidUTF8(strings.TrimRight(string(line), "\r\n"), "\uFFFD")})
	}
	split := func(stream string, chunk []byte) error {
		buf := pending[stream]
		buf.Write(chunk)
		for {
			i := bytes.IndexByte(buf.Bytes(), '\n')
			if i < 0 {
				if buf.Len() < maxLogLine {
					return nil
				}
				i = maxLogLine - 1
			}
			if err := emit(stream, buf.Next(i+1)); err != nil {
				return err
			}
		}
	}
	var err error
	if l.tty {
		buf := make([]byte, 32<<10)
		for err == nil {
			var n int
			n, err = l.body.Read(buf)
			if serr := split("stdout", buf[:n]); serr != nil {
				return serr
			}
		}
		if errors.Is(err, io.EOF) {
			err = nil
		}
	} else {
		err = Demux(l.body, split)
	}
	if err != nil {
		return err
	}
	for _, stream := range []string{"stdout", "stderr"} {
		if rest := pending[stream].Bytes(); len(rest) > 0 {
			if err := emit(stream, rest); err != nil {
				return err
			}
		}
	}
	return nil
}
