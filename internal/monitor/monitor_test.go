package monitor

import (
	"context"
	"os/exec"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
)

const looks = `Welcome!
=not from the script
=host
web-01
=os
PRETTY_NAME="Ubuntu 24.04.2 LTS"
=cpu
cpu  100 0 100 700 100 0 0 0 50 0
=memory
MemTotal:       16000000 kB
MemFree:         1000000 kB
MemAvailable:   10000000 kB
=uptime
1000.00 5000.00
=route
Iface	Destination	Gateway 	Flags
eth0	00000000	0100000A	0003
eth0	0000000A	00000000	0001
=net
Inter-|   Receive                                                |  Transmit
 face |bytes    packets errs drop fifo frame compressed multicast|bytes    packets
    lo: 999 1 0 0 0 0 0 0 999 1 0 0 0 0 0 0
  eth0:1000 1 0 0 0 0 0 0 2000 1 0 0 0 0 0 0
docker0: 5000 1 0 0 0 0 0 0 5000 1 0 0 0 0 0 0
=disks
Filesystem     1024-blocks     Used Available Capacity Mounted on
tmpfs              1000      10    990       1% /run
/dev/sda2          1000     110    890      11% /boot
/dev/sda1          1000     500    400      56% /
/dev/loop3           10      10      0     100% /snap/core/1
/dev/sda1          1000     500    400      56% /var/snap
/dev/sdb1          1000     100    900      10% /my disk
=users
asha pts/0 2026-12-28 12:00 (10.0.0.5)
asha pts/1 2026-12-28 12:00 (10.0.0.5)
root tty1 2026-12-28 12:00
=end
=cpu
cpu  150 0 150 850 150 0 0 0 90 0
=memory
MemTotal:       16000000 kB
MemFree:         1000000 kB
MemAvailable:   12000000 kB
=uptime
1002.00 5000.00
=route
eth0	00000000	0100000A	0003
=net
  eth0:3000 1 0 0 0 0 0 0 12000 1 0 0 0 0 0 0
=end
`

func TestParse(t *testing.T) {
	var got []Stats
	parse(strings.NewReader(strings.ReplaceAll(looks, "\n", "\r\n")), func(s Stats) { got = append(got, s) })
	want := Stats{
		Host: "web-01", OS: "Ubuntu 24.04.2 LTS", CPU: 100.0 / 3,
		MemUsed: 4_000_000 * 1024, Mem: 16_000_000 * 1024, Up: 5000, Down: 1000, Uptime: 1002,
		Users: []User{{"asha", 2}, {"root", 1}},
		Disks: []Disk{{"/", 500 * 1024, 900 * 1024}, {"/boot", 110 * 1024, 1000 * 1024}, {"/my disk", 100 * 1024, 1000 * 1024}},
	}
	if len(got) != 1 || !reflect.DeepEqual(got[0], want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
}

// Other systems and unfriendly servers must not cause trouble.
func TestParseNonsense(t *testing.T) {
	for _, text := range []string{
		"", "ran: exec sh -s", strings.Repeat("=end\n", 100), strings.Repeat("x", 100_000),
		"=cpu\n" + strings.Repeat("cpu 1\n", 100_000), strings.Repeat("=cpu\ncpu\n=uptime\n=net\n:\n=disks\n/\n=end\n", 50),
		"=cpu\ncpu 5 5 5 5 5\n=uptime\n5\n=end\n=cpu\ncpu 1 1 1 1 1\n=uptime\n1\n=end\n",
	} {
		parse(strings.NewReader(text), func(s Stats) { t.Errorf("%.40q gave %+v", text, s) })
	}
}

func TestScript(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the script runs on Linux servers")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	var got Stats
	w := New(ctx, func(s Stats) { got = s; cancel() })
	cmd := exec.Command("sh", "-s")
	if err := w.Start(cmd); err != nil {
		t.Fatal(err)
	}
	_ = w.Wait(cmd)
	if got.Host == "" || got.Mem == 0 || got.MemUsed == 0 || got.MemUsed > got.Mem || got.Uptime == 0 || got.CPU < 0 || got.CPU > 100 || len(got.Disks) == 0 {
		t.Errorf("%+v", got)
	}
}
