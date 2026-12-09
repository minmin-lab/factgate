#!/usr/bin/env python3
"""Host clock check for formal campaigns (no root needed).

On 2026-12-03 this host's kernel tick (adjtimex) had been moved off 10000, so
CLOCK_MONOTONIC ran 2-9 % fast, and systemd-timesyncd stepped the wall clock
back 1-5 s about every 30 s. The backward steps made the Gateway write a
consumed_at earlier than created_at and refuse settlements. Every timed number
also depends on CLOCK_MONOTONIC. The author fixed the host (timesyncd disabled,
tick 10000). This script verifies that fix and keeps watching it:

  clock-check.py --preflight [--window 60]
      blocks for the window; exit 0 only if tick == 10000, systemd-timesyncd
      is not active, and CLOCK_MONOTONIC / CLOCK_MONOTONIC_RAW over the
      window is within 1 +/- 0.0005. Prints one JSON line.
  clock-check.py --monitor-state FILE
      one sample per call (the campaign monitor calls it every minute);
      the ratio and the wall-clock step are measured against the previous
      sample kept in FILE. Exit 1 when out of bounds or when the wall clock
      stepped back more than 0.5 s.
  clock-check.py --sample [--window 2]
      the same fields over a short window, always exit 0 (recorded in each
      deployment's environment manifest).
"""
import ctypes
import json
import os
import subprocess
import sys
import time

TICK_EXPECTED = 10000
RATIO_TOLERANCE = 0.0005
BACKSTEP_TOLERANCE_S = 0.5


class Timeval(ctypes.Structure):
    _fields_ = [("tv_sec", ctypes.c_long), ("tv_usec", ctypes.c_long)]


class Timex(ctypes.Structure):
    _fields_ = [("modes", ctypes.c_uint), ("offset", ctypes.c_long), ("freq", ctypes.c_long),
                ("maxerror", ctypes.c_long), ("esterror", ctypes.c_long), ("status", ctypes.c_int),
                ("constant", ctypes.c_long), ("precision", ctypes.c_long), ("tolerance", ctypes.c_long),
                ("time", Timeval), ("tick", ctypes.c_long), ("ppsfreq", ctypes.c_long),
                ("jitter", ctypes.c_long), ("shift", ctypes.c_int), ("stabil", ctypes.c_long),
                ("jitcnt", ctypes.c_long), ("calcnt", ctypes.c_long), ("errcnt", ctypes.c_long),
                ("stbcnt", ctypes.c_long), ("tai", ctypes.c_int), ("_padding", ctypes.c_int * 11)]


def adjtimex():
    """Read-only adjtimex (modes = 0): allowed without privileges."""
    libc = ctypes.CDLL(None, use_errno=True)
    timex = Timex()
    timex.modes = 0
    if libc.adjtimex(ctypes.byref(timex)) < 0:
        raise OSError(ctypes.get_errno(), "adjtimex")
    # freq is in units of 2^-16 ppm
    return timex.tick, timex.freq / 65536.0, timex.status


def timesyncd_state():
    try:
        out = subprocess.run(["systemctl", "is-active", "systemd-timesyncd"], capture_output=True,
                             text=True, timeout=10)
        return out.stdout.strip() or "unknown"
    except (OSError, subprocess.SubprocessError):
        return "unknown"


def clocks():
    return (time.clock_gettime(time.CLOCK_MONOTONIC), time.clock_gettime(time.CLOCK_MONOTONIC_RAW),
            time.clock_gettime(time.CLOCK_REALTIME))


def record(mono_delta, raw_delta, wall_delta, window):
    tick, freq, status = adjtimex()
    ratio = mono_delta / raw_delta if raw_delta > 0 else None
    # A wall clock that advanced less than the raw clock stepped back.
    backstep = (raw_delta - wall_delta) if wall_delta < raw_delta - BACKSTEP_TOLERANCE_S else 0.0
    result = {"record": "taskgate-host-clock-v1", "utc": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()),
              "tick": tick, "freq_ppm": round(freq, 3), "adjtimex_status": status,
              "timesyncd": timesyncd_state(), "window_s": round(window, 3),
              "mono_raw_ratio": round(ratio, 7) if ratio else None,
              "wall_backstep_s": round(backstep, 3)}
    problems = []
    if tick != TICK_EXPECTED:
        problems.append(f"adjtimex tick {tick} != {TICK_EXPECTED}")
    if result["timesyncd"] == "active":
        problems.append("systemd-timesyncd is active")
    if ratio is None or abs(ratio - 1.0) > RATIO_TOLERANCE:
        problems.append(f"CLOCK_MONOTONIC/CLOCK_MONOTONIC_RAW {ratio} outside 1+/-{RATIO_TOLERANCE}")
    if backstep > 0:
        problems.append(f"wall clock stepped back {backstep:.3f} s")
    result["status"] = "fail" if problems else "pass"
    result["problems"] = problems
    return result


def measure(window):
    m0, r0, w0 = clocks()
    time.sleep(window)
    m1, r1, w1 = clocks()
    return record(m1 - m0, r1 - r0, w1 - w0, r1 - r0)


def main(argv):
    if not argv:
        print(__doc__, file=sys.stderr)
        return 2
    mode = argv[0]
    if mode in ("--preflight", "--sample"):
        window = 60.0 if mode == "--preflight" else 2.0
        if "--window" in argv:
            window = float(argv[argv.index("--window") + 1])
        if mode == "--preflight" and window < 60:
            print("clock-check: the preflight window is at least 60 s", file=sys.stderr)
            return 2
        result = measure(window)
        print(json.dumps(result, separators=(",", ":")))
        return 0 if mode == "--sample" or result["status"] == "pass" else 1
    if mode == "--monitor-state" and len(argv) == 2:
        path = argv[1]
        now = clocks()
        previous = None
        try:
            with open(path, encoding="utf-8") as handle:
                previous = json.load(handle)
        except (OSError, ValueError):
            previous = None
        tmp = path + ".tmp"
        with open(tmp, "w", encoding="utf-8") as handle:
            json.dump({"mono": now[0], "raw": now[1], "wall": now[2]}, handle)
        os.replace(tmp, path)
        if previous is None:
            tick, freq, status = adjtimex()
            print(json.dumps({"record": "taskgate-host-clock-v1", "status": "first_sample", "tick": tick,
                              "timesyncd": timesyncd_state()}, separators=(",", ":")))
            return 1 if tick != TICK_EXPECTED else 0
        result = record(now[0] - previous["mono"], now[1] - previous["raw"], now[2] - previous["wall"],
                        now[1] - previous["raw"])
        print(json.dumps(result, separators=(",", ":")))
        return 0 if result["status"] == "pass" else 1
    print(__doc__, file=sys.stderr)
    return 2


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
