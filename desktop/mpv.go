package main

import (
	"bufio"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os/exec"
	"runtime"
	"sync"
	"time"
)

//go:embed input.conf
var inputConf []byte

//go:embed controls.lua
var controlsLua []byte

// mpvArgs: the window is ours (title, keys, no default bindings), and the
// stream is the core on this machine, so silence means the broadcast is late,
// never a dead link (Android lost its buffer to an 8 s read timeout).
// The controls over the video are our script (controls.lua); mpv's own are off.
func mpvArgs(ipcPath, inputConfPath, controlsPath string) []string {
	args := []string{
		"--idle=yes", "--force-window=yes", "--title=Swarm", "--keep-open=yes",
		"--no-input-default-bindings", "--input-conf=" + inputConfPath,
		"--input-ipc-server=" + ipcPath,
		"--network-timeout=300", "--stream-lavf-o=reconnect=1,reconnect_streamed=1",
		"--cache=yes", "--demuxer-max-bytes=64MiB", "--demuxer-readahead-secs=10",
		// What was played is the core's to keep: mpv held over 100 MB of it for
		// nothing. A little stays, for a change of audio track.
		"--demuxer-max-back-bytes=8MiB", "--demuxer-donate-buffer=no",
		// The video card decodes: in software (mpv's default) a channel took
		// over three times the processor. Only the decoders mpv trusts,
		// and in software again if one fails. -copy: every filter still works.
		"--hwdec=auto-copy",
		"--osd-font-size=40", "--osd-bar=no", "--volume-max=100",
		// The messages start under the controls' top bar (controls.lua: its
		// buttons reach 66 of the 720 OSD units), not on top of it.
		"--osd-margin-y=84",
		"--focus-on=all", // a new link brings the window to the front
		// 60% of the screen's width, the height from the picture. Without it a
		// channel still searching (no picture yet) opened in a small box where
		// the channel panel and the messages hardly fit.
		"--geometry=" + playerGeometry,
		"--osc=no",
	}
	if runtime.GOOS == "linux" {
		// The desktop matches the window to swarm.desktop: our name and icon.
		// --gpu-sw: without GPU drivers (a VM, a bare install) mpv 0.41 rejects
		// Mesa's software renderer, falls back to X11 and aborts on an assertion.
		args = append(args, "--x11-name=swarm", "--wayland-app-id=swarm", "--gpu-sw=yes")
	}
	if controlsPath != "" {
		args = append(args, "--script="+controlsPath)
		if uiLang == "es" { // controls.lua speaks Spanish too
			args = append(args, "--script-opts=canalpeer-lang=es")
		}
	}
	return args
}

type mpvEvent struct {
	Name     string
	Property string
	Data     any
	Args     []string
	Reason   string // end-file: "eof", "stop", "error", ...
}

type mpvReply struct {
	Error string
	Data  any
}

// mpv drives one mpv process over its JSON IPC.
type mpv struct {
	conn   net.Conn
	mu     sync.Mutex
	nextID int
	wait   map[int]chan mpvReply
	ev     chan mpvEvent
	obsID  int
}

func dialMpv(ipcPath string) (*mpv, error) {
	conn, err := dialIPC(ipcPath)
	if err != nil {
		return nil, err
	}
	// Room for a burst (a fast zap, keys held down): a full queue drops events.
	m := &mpv{conn: conn, wait: map[int]chan mpvReply{}, ev: make(chan mpvEvent, 256)}
	go m.read()
	return m, nil
}

// startMpv launches mpv and connects to it; the IPC socket appears shortly
// after start. mpv dies with the app however the app ends (startChild);
// release, once cmd has been waited for, lets go of what ensures it.
func startMpv(ctx context.Context, bin string, args []string, ipcPath string) (m *mpv, cmd *exec.Cmd, release func(), err error) {
	cmd = exec.CommandContext(ctx, bin, args...)
	if release, err = startChild(cmd); err != nil {
		return nil, nil, nil, err
	}
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		m, err := dialMpv(ipcPath)
		if err == nil {
			return m, cmd, release, nil
		}
		if time.Now().After(deadline) {
			cmd.Process.Kill()
			cmd.Wait() // reaped, not left a zombie for the app's life
			release()
			return nil, nil, nil, fmt.Errorf("mpv IPC: %w", err)
		}
	}
}

// maxLine is the longest message read; a longer one is skipped whole.
const maxLine = 1 << 20

func (m *mpv) read() {
	defer close(m.ev)
	r := bufio.NewReaderSize(m.conn, maxLine)
	for {
		line, err := r.ReadSlice('\n')
		if err == bufio.ErrBufferFull {
			// A reply too long to be ours to read (a huge clipboard, asked by
			// the paste key): skipped, so its request times out. Giving up on
			// the connection instead would leave mpv running with nobody to drive it.
			for err == bufio.ErrBufferFull {
				_, err = r.ReadSlice('\n')
			}
			if err != nil {
				break
			}
			continue
		}
		if err != nil {
			break
		}
		var msg struct {
			RequestID *int     `json:"request_id"`
			Error     string   `json:"error"`
			Data      any      `json:"data"`
			Event     string   `json:"event"`
			Name      string   `json:"name"`
			Args      []string `json:"args"`
			Reason    string   `json:"reason"`
		}
		if json.Unmarshal(line, &msg) != nil {
			continue
		}
		if msg.Event != "" {
			select {
			case m.ev <- mpvEvent{Name: msg.Event, Property: msg.Name, Data: msg.Data, Args: msg.Args, Reason: msg.Reason}:
			default: // a stuck consumer must not stall replies; the player reads state it relies on with get
			}
			continue
		}
		if msg.RequestID != nil {
			m.mu.Lock()
			ch := m.wait[*msg.RequestID]
			delete(m.wait, *msg.RequestID)
			m.mu.Unlock()
			if ch != nil {
				ch <- mpvReply{msg.Error, msg.Data}
			}
		}
	}
	m.mu.Lock()
	for id, ch := range m.wait {
		close(ch)
		delete(m.wait, id)
	}
	m.mu.Unlock()
}

var requestTimeout = 5 * time.Second // a var: tests wait less

func (m *mpv) request(args ...any) (any, error) {
	m.mu.Lock()
	m.nextID++
	id := m.nextID
	ch := make(chan mpvReply, 1)
	m.wait[id] = ch
	m.mu.Unlock()
	forget := func() {
		m.mu.Lock()
		delete(m.wait, id)
		m.mu.Unlock()
	}
	b, _ := json.Marshal(map[string]any{"command": args, "request_id": id})
	// An mpv that stopped reading (hung) must not hang the player in Write.
	m.conn.SetWriteDeadline(time.Now().Add(requestTimeout))
	if _, err := m.conn.Write(append(b, '\n')); err != nil {
		forget()
		return nil, err
	}
	select {
	case r, ok := <-ch:
		if !ok {
			return nil, errors.New("mpv closed")
		}
		if r.Error != "success" {
			return nil, fmt.Errorf("mpv %v: %s", args[0], r.Error)
		}
		return r.Data, nil
	case <-time.After(requestTimeout):
		forget() // a late reply finds nobody waiting
		return nil, fmt.Errorf("mpv %v: timeout", args[0])
	}
}

func (m *mpv) command(args ...any) error { _, err := m.request(args...); return err }

func (m *mpv) get(prop string) (any, error) { return m.request("get_property", prop) }

func (m *mpv) observe(prop string) error {
	m.mu.Lock()
	m.obsID++
	id := m.obsID
	m.mu.Unlock()
	return m.command("observe_property", id, prop)
}

func (m *mpv) events() <-chan mpvEvent { return m.ev }

func (m *mpv) showText(text string, ms int) error { return m.command("show-text", text, ms) }

func (m *mpv) close() error { return m.conn.Close() }
