package sshexec

import (
	"net"

	"golang.org/x/crypto/ssh/agent"
)

func acceptLoop(l net.Listener, a agent.Agent) {
	for {
		c, err := l.Accept()
		if err != nil {
			return
		}
		go func() {
			defer c.Close()
			_ = agent.ServeAgent(a, c)
		}()
	}
}
