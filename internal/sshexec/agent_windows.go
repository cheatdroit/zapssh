package sshexec

import (
	"crypto/rand"
	"encoding/hex"
	"os"

	"github.com/Microsoft/go-winio"
	"golang.org/x/crypto/ssh/agent"
	"golang.org/x/sys/windows"
)

var forwardedSignals []os.Signal

// privateDir uses the user's temporary folder, which other users cannot read.
func privateDir() (string, error) { return os.MkdirTemp("", "velosh-") }

func serveAgent(a agent.Agent, _ string) (string, func(), error) {
	id := make([]byte, 16)
	if _, err := rand.Read(id); err != nil {
		return "", nil, err
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return "", nil, err
	}
	path := `\\.\pipe\velosh-` + hex.EncodeToString(id)
	l, err := winio.ListenPipe(path, &winio.PipeConfig{
		// Only the current user may open the pipe.
		SecurityDescriptor: "D:P(A;;GA;;;" + user.User.Sid.String() + ")",
	})
	if err != nil {
		return "", nil, err
	}
	go acceptLoop(l, a)
	return path, func() { l.Close() }, nil
}
