// Package monitor reads how busy a Linux server is: processor, memory,
// network, disks and users. It runs one small shell script over ssh.
package monitor

import (
	"bufio"
	"context"
	"io"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/cheatdroit/zapssh/internal/tty"
)

// Stats is one look at a server. Sizes are in bytes.
type Stats struct {
	Host    string  `json:"host"`
	OS      string  `json:"os"`
	CPU     float64 `json:"cpu"` // percent of all processors
	MemUsed uint64  `json:"memUsed"`
	Mem     uint64  `json:"mem"`
	Up      float64 `json:"up"` // bytes sent per second
	Down    float64 `json:"down"`
	Uptime  float64 `json:"uptime"` // seconds
	Users   []User  `json:"users"`
	Disks   []Disk  `json:"disks"`
}

// User is someone logged in, Count times.
type User struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

// Disk is a mounted file system.
type Disk struct {
	Mount string `json:"mount"`
	Used  uint64 `json:"used"`
	Size  uint64 `json:"size"` // that users can use
}

// Limits on what a server can make us keep.
const (
	maxLine  = 4096
	maxLines = 2000 // of one look
	maxShown = 32   // users and disks
)

// firstLook is how long a server may take. Something that isn't Linux may not
// answer at all.
const firstLook = 30 * time.Second

// Watcher runs the script. It implements sshexec.Terminal, but has nobody to
// answer questions.
type Watcher struct {
	ctx  context.Context
	show func(Stats)
	stop func()
	read sync.WaitGroup
}

// New gives every look at the server to show, until ctx ends.
func New(ctx context.Context, show func(Stats)) *Watcher { return &Watcher{ctx: ctx, show: show} }

// Start runs cmd, which must run Command on the server.
func (w *Watcher) Start(cmd *exec.Cmd) error {
	hide(cmd)
	cmd.Stdin = strings.NewReader(script)
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	end := func() { _ = cmd.Process.Kill() }
	unwatch := context.AfterFunc(w.ctx, end)
	late := time.AfterFunc(firstLook, end)
	w.stop = func() { unwatch(); late.Stop() }
	w.read.Go(func() {
		parse(out, func(s Stats) {
			late.Stop()
			w.show(s)
		})
		end() // it said something that is not from the script
	})
	return nil
}

// Wait waits for cmd to end.
func (w *Watcher) Wait(cmd *exec.Cmd) error {
	defer w.stop()
	w.read.Wait() // before Wait, which closes the pipe
	return cmd.Wait()
}

// Ask refuses: the user did not ask for this connection.
func (w *Watcher) Ask(string, bool) (string, error) { return "", tty.ErrNoTerminal }

// CancelAsk does nothing, because no question is ever open.
func (w *Watcher) CancelAsk() {}

// Connected does nothing; the first look says the same.
func (w *Watcher) Connected() {}

// counters only grow; the difference between two looks is what counts.
type counters struct {
	busy, total uint64 // processor time
	up, down    uint64
	uptime      float64
}

// parse reads the script's output. Text before it, such as a greeting, is
// ignored.
func parse(r io.Reader, show func(Stats)) {
	in := bufio.NewScanner(r)
	in.Buffer(nil, maxLine)
	var last counters
	s := Stats{Users: []User{}, Disks: []Disk{}} // never null for the page
	part, lines := "", map[string][]string{}
	count := 0
	for in.Scan() {
		line := strings.TrimRight(in.Text(), "\r")
		if count++; count > maxLines {
			return
		}
		if !strings.HasPrefix(line, "=") {
			if part != "" {
				lines[part] = append(lines[part], line)
			}
			continue
		}
		if part = line[1:]; part != "end" {
			lines[part] = []string{}
			continue
		}
		now := counters{uptime: number(lines["uptime"])}
		now.busy, now.total = processor(lines["cpu"])
		now.up, now.down = network(lines["net"], lines["route"])
		s.Uptime = now.uptime
		s.MemUsed, s.Mem = memory(lines["memory"])
		if l, ok := lines["host"]; ok {
			s.Host = strings.Join(l, " ")
		}
		if l, ok := lines["os"]; ok {
			s.OS = strings.Trim(strings.TrimPrefix(strings.Join(l, " "), "PRETTY_NAME="), `"'`)
		}
		if l, ok := lines["disks"]; ok {
			s.Disks = disks(l)
		}
		if l, ok := lines["users"]; ok {
			s.Users = users(l)
		}
		if time := now.uptime - last.uptime; last.total > 0 && time > 0 {
			s.CPU = 100 * grown(last.busy, now.busy) / max(1, grown(last.total, now.total))
			s.Up, s.Down = grown(last.up, now.up)/time, grown(last.down, now.down)/time
			show(s)
		}
		last, part, lines, count = now, "", map[string][]string{}, 0
	}
}

// grown is 0 if a counter started again.
func grown(from, to uint64) float64 {
	if to < from {
		return 0
	}
	return float64(to - from)
}

func number(lines []string) float64 {
	n, _ := strconv.ParseFloat(field(strings.Join(lines, " "), 0), 64)
	return n
}

func field(line string, i int) string {
	if f := strings.Fields(line); i < len(f) {
		return f[i]
	}
	return ""
}

func whole(s string) uint64 {
	n, _ := strconv.ParseUint(s, 10, 64)
	return n
}

// processor reads the first line of /proc/stat: user, nice, system, idle,
// waiting for disks, two kinds of interrupts, and time taken by other virtual
// machines. What follows is already part of user.
func processor(lines []string) (busy, total uint64) {
	f := strings.Fields(strings.Join(lines, " "))
	if len(f) < 5 || f[0] != "cpu" {
		return 0, 0
	}
	for i, v := range f[1:min(len(f), 9)] {
		n := whole(v)
		total += n
		if i != 3 && i != 4 {
			busy += n
		}
	}
	return busy, total
}

func memory(lines []string) (used, total uint64) {
	m := map[string]uint64{}
	for _, l := range lines {
		m[field(l, 0)] = whole(field(l, 1)) * 1024
	}
	free, ok := m["MemAvailable:"]
	if !ok { // before Linux 3.14
		free = m["MemFree:"] + m["Buffers:"] + m["Cached:"]
	}
	total = m["MemTotal:"]
	return total - min(free, total), total
}

// network adds up the devices that lead to the internet. Others, such as
// bridges of containers, would count the same bytes again.
func network(lines, routes []string) (up, down uint64) {
	var outside []string
	for _, l := range routes {
		if field(l, 1) == "00000000" && !slices.Contains(outside, field(l, 0)) {
			outside = append(outside, field(l, 0))
		}
	}
	for _, l := range lines {
		name, rest, ok := strings.Cut(l, ":")
		if name = strings.TrimSpace(name); !ok || name == "lo" || len(outside) > 0 && !slices.Contains(outside, name) {
			continue
		}
		down += whole(field(rest, 0))
		up += whole(field(rest, 8))
	}
	return up, down
}

// disks reads df's table. It leaves out what is not a disk, such as tmpfs, and
// images that are always full. / comes first.
func disks(lines []string) []Disk {
	list := []Disk{}
	seen := map[string]bool{}
	for _, l := range lines {
		f := strings.Fields(l)
		if len(f) < 6 || len(list) == maxShown {
			continue
		}
		device, mount := f[0], strings.Join(f[5:], " ")
		if mount != "/" && (!strings.HasPrefix(device, "/dev/") || strings.HasPrefix(device, "/dev/loop") || seen[device]) {
			continue
		}
		used, free := whole(f[2])*1024, whole(f[3])*1024
		if used+free == 0 {
			continue
		}
		seen[device] = true
		list = append(list, Disk{Mount: mount, Used: used, Size: used + free})
	}
	slices.SortStableFunc(list, func(a, b Disk) int { return strings.Compare(a.Mount, b.Mount) })
	return list
}

func users(lines []string) []User {
	list := []User{}
	for _, l := range lines {
		name := field(l, 0)
		i := slices.IndexFunc(list, func(u User) bool { return u.Name == name })
		if i >= 0 {
			list[i].Count++
		} else if name != "" && len(list) < maxShown {
			list = append(list, User{Name: name, Count: 1})
		}
	}
	return list
}
