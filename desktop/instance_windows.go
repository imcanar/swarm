package main

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"os"
	"time"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
)

// userSID is this process's user, as a string ("S-1-5-21-…"); "" if unknown.
func userSID() string {
	u, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return ""
	}
	return u.User.Sid.String()
}

// A named pipe, not AF_UNIX in %TEMP%: user names with accents (José, Begoña)
// must not break it. Pipe names are one namespace for every user of the
// machine: the name carries the user's SID, the pipe admits that user alone
// (listenInstance), and a pipe of the name served by anyone else is not
// taken for ours (dialInstance).
func instancePath() string {
	if sid := userSID(); sid != "" {
		return `\\.\pipe\swarm-` + sid
	}
	return `\\.\pipe\swarm-` + os.Getenv("USERNAME")
}

// mpvIPCPath is the pipe mpv serves for this process (ipcPath): a name no
// other user can guess ahead, and dialIPC checks who serves it.
func mpvIPCPath() string {
	b := make([]byte, 8)
	rand.Read(b)
	return fmt.Sprintf(`\\.\pipe\swarm-mpv-%d-%s`, os.Getpid(), hex.EncodeToString(b))
}

func listenInstance(path string) (net.Listener, error) {
	sid := userSID()
	if sid == "" {
		return nil, errors.New("instance: no user to make the pipe for")
	}
	// A protected DACL: this user, nobody else, connects or adds instances.
	return winio.ListenPipe(path, &winio.PipeConfig{SecurityDescriptor: "D:P(A;;GA;;;" + sid + ")"})
}

func dialInstance(path string) (net.Conn, error) { return dialOwnPipe(path) }

func removeStaleInstance(string) {} // a pipe dies with its process

// dialOwnPipe connects to the pipe at path if a process of this user serves
// it: one another user made first (to take the links, or mpv's control) is
// refused.
func dialOwnPipe(path string) (net.Conn, error) {
	timeout := time.Second
	c, err := winio.DialPipe(path, &timeout)
	if err != nil {
		return nil, err
	}
	if err := servedByThisUser(c); err != nil {
		c.Close()
		return nil, err
	}
	return c, nil
}

func servedByThisUser(c net.Conn) error {
	f, ok := c.(interface{ Fd() uintptr })
	if !ok {
		return errors.New("pipe: no handle")
	}
	var pid uint32
	if err := windows.GetNamedPipeServerProcessId(windows.Handle(f.Fd()), &pid); err != nil {
		return fmt.Errorf("pipe: its server: %w", err)
	}
	p, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return fmt.Errorf("pipe: its server: %w", err) // another user's process denies it
	}
	defer windows.CloseHandle(p)
	var token windows.Token
	if err := windows.OpenProcessToken(p, windows.TOKEN_QUERY, &token); err != nil {
		return fmt.Errorf("pipe: its server: %w", err)
	}
	defer token.Close()
	u, err := token.GetTokenUser()
	if err != nil {
		return fmt.Errorf("pipe: its server: %w", err)
	}
	if sid := userSID(); sid == "" || u.User.Sid.String() != sid {
		return errors.New("pipe: served by another user")
	}
	return nil
}
