package sshexec

import (
	"crypto/rand"
	"encoding/hex"
	"net"
	"os"
	"time"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
)

var forwardedSignals []os.Signal

const (
	defaultUserAgent = `\\.\pipe\openssh-ssh-agent`
	// ssh turns %% into %, then cmd.exe expands the variable.
	connectedCommand = `"%%` + envSelf + `%%" ` + connectedArg
)

// privateDir uses the user's temporary folder, which other users cannot read.
func privateDir() (string, error) { return os.MkdirTemp("", "zapssh-") }

func listen(_, name string) (net.Listener, string, error) {
	id := make([]byte, 16)
	if _, err := rand.Read(id); err != nil {
		return nil, "", err
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, "", err
	}
	path := `\\.\pipe\zapssh-` + name + "-" + hex.EncodeToString(id)
	l, err := winio.ListenPipe(path, &winio.PipeConfig{
		// Only the current user may open the pipe.
		SecurityDescriptor: "D:P(A;;GA;;;" + user.User.Sid.String() + ")",
	})
	return l, path, err
}

func endProcess(p *os.Process) { _ = p.Kill() }

func dial(path string) (net.Conn, error) {
	timeout := 5 * time.Second
	return winio.DialPipe(path, &timeout)
}

// endedByCtrlC recognises Ctrl+C typed before ssh had the terminal to itself.
func endedByCtrlC(s *os.ProcessState) bool {
	const statusControlCExit = 0xC000013A
	return uint32(s.ExitCode()) == statusControlCExit
}
