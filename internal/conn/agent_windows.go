package conn

import (
	"context"
	"io"
	"os"
	"os/user"
	"strings"
)

const pipeDir = `\\.\pipe\`

// systemAgents opens the Windows OpenSSH agent, an SSH_AUTH_SOCK pipe and
// Pageant (0.77 or newer, which listens on pageant.<user>.<hash>).
func systemAgents(context.Context) []io.ReadWriteCloser {
	paths := []string{pipeDir + "openssh-ssh-agent"}
	if sock := os.Getenv("SSH_AUTH_SOCK"); strings.HasPrefix(sock, pipeDir) && sock != paths[0] {
		paths = append(paths, sock)
	}
	paths = append(paths, pageantPipes()...)

	var agents []io.ReadWriteCloser
	for _, p := range paths {
		f, err := os.OpenFile(p, os.O_RDWR, 0)
		if err == nil {
			agents = append(agents, f)
		}
	}
	return agents
}

func pageantPipes() []string {
	u, err := user.Current()
	if err != nil {
		return nil
	}
	name := u.Username[strings.LastIndex(u.Username, `\`)+1:]
	dir, err := os.Open(pipeDir)
	if err != nil {
		return nil
	}
	defer func() { _ = dir.Close() }()
	// The pipe namespace can end with an error after listing the names.
	names, _ := dir.Readdirnames(-1)
	var pipes []string
	for _, n := range names {
		if strings.HasPrefix(n, "pageant."+name+".") {
			pipes = append(pipes, pipeDir+n)
		}
	}
	return pipes
}
