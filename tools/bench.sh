#!/bin/sh
# Runs the Go benchmarks (10 runs each at 1, 2 and 4 CPUs) and summarises
# them with benchstat (median and 95% confidence interval).
#
#   tools/bench.sh          -> bench.txt and benchstat.txt in the repo root
#   tools/bench.sh -save    -> also keeps a copy, with the machine details,
#                              in tests/benchmarks/<date>-<time>-<commit>/
#
# BENCH=regex limits which benchmarks run (default: all).
set -eu

save=0
for arg in "$@"; do
	case "$arg" in
	-save) save=1 ;;
	*) echo "usage: $0 [-save]" >&2; exit 2 ;;
	esac
done

cd "$(dirname "$0")/.."
export GOAMD64="${GOAMD64:-v1}" # same setting as the Makefile
benchstat=golang.org/x/perf/cmd/benchstat@v0.0.0-20261117185222-4febdb082b2c

# Machine and settings, written before the run so they describe it.
env_report() {
	echo "date: $(date '+%Y-%m-%d %H:%M:%S %Z')"
	echo "commit: $(git rev-parse HEAD)"
	if [ -n "$(git status --porcelain --untracked-files=no)" ]; then
		echo "working tree: MODIFIED (numbers are not for a committed state)"
	else
		echo "working tree: clean"
	fi
	echo "go: $(go version)"
	echo "GOAMD64: $GOAMD64"
	echo "kernel: $(uname -sr)"
	lscpu 2>/dev/null | grep -E '^(Model name|CPU\(s\)|Thread\(s\) per core|CPU max MHz|CPU min MHz):' || true
	echo "governor: $(cat /sys/devices/system/cpu/cpu0/cpufreq/scaling_governor 2>/dev/null || echo unknown)"
	for p in /sys/class/power_supply/*; do
		[ -e "$p" ] || continue
		echo "power $(basename "$p"): online=$(cat "$p/online" 2>/dev/null || echo -) status=$(cat "$p/status" 2>/dev/null || echo -) capacity=$(cat "$p/capacity" 2>/dev/null || echo -)"
	done
	echo "memory: $(free -h 2>/dev/null | awk '/^Mem:/ {print $2 " total, " $7 " available"}')"
	echo "load before run: $(cut -d' ' -f1-3 /proc/loadavg 2>/dev/null || echo unknown)"
	echo "command: go test ./... -run='^\$' -bench='${BENCH:-.}' -benchmem -count=10 -cpu=1,2,4"
}

env_report > bench-env.txt
cat bench-env.txt

# tee keeps the run visible; its exit status would hide a failing go test,
# so go test's own status goes through a file and is checked afterwards.
status_file=$(mktemp)
trap 'rm -f "$status_file"' EXIT
{
	rc=0
	go test ./... -run='^$' -bench="${BENCH:-.}" -benchmem -count=10 -cpu=1,2,4 || rc=$?
	echo "$rc" > "$status_file"
} | tee bench.txt
status=$(cat "$status_file")
if [ "$status" != 0 ]; then
	echo "benchmarks failed (go test exit $status); nothing summarised or saved" >&2
	exit "$status"
fi
go run "$benchstat" bench.txt | tee benchstat.txt

if [ "$save" = 1 ]; then
	dir="tests/benchmarks/$(date '+%Y%m%d-%H%M')-$(git rev-parse --short HEAD)"
	mkdir -p "$dir"
	cp bench-env.txt "$dir/environment.txt"
	cp bench.txt "$dir/bench.txt"
	cp benchstat.txt "$dir/benchstat.txt"
	echo "saved to $dir"
fi
