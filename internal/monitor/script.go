package monitor

// Command starts a shell that takes the script from its input. exec works in
// every login shell.
var Command = []string{"exec", "sh", "-s"}

// script prints what Linux knows about itself, again and again. It only reads,
// and ends with the connection because it can't print any more. Disks and users
// change slowly, so they are read less often. df -l leaves out network disks,
// which can hang.
const script = `LC_ALL=C; export LC_ALL
[ -r /proc/stat ] && [ -r /proc/meminfo ] || exit 0
echo "=host"; uname -n
echo "=os"; grep '^PRETTY_NAME=' /etc/os-release 2>/dev/null
i=0
while :; do
  echo "=cpu"; head -n 1 /proc/stat
  echo "=memory"; head -n 8 /proc/meminfo
  echo "=uptime"; cat /proc/uptime
  echo "=route"; cat /proc/net/route 2>/dev/null
  echo "=net"; cat /proc/net/dev 2>/dev/null
  if [ $((i % 15)) = 0 ]; then
    echo "=disks"; df -lkP 2>/dev/null || df -kP 2>/dev/null
    echo "=users"; who 2>/dev/null
  fi
  echo "=end" || exit 0
  i=$((i + 1))
  if [ $i = 1 ]; then sleep 1; else sleep 2; fi
done
exit 0
`
