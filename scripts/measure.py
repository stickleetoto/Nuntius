#!/usr/bin/env python3
"""Measure start time and idle MCP memory of one binary.

Usage: python3 scripts/measure.py path/to/nuntius
Runs on Windows and Linux with the standard library only.
"""
import json
import os
import statistics
import subprocess
import sys
import tempfile
import time

INITIALIZE = b'{"jsonrpc":"2.0","id":1,"method":"initialize"}\n'


def memory(process):
    """Return (peak working set, private memory) in MiB."""
    if os.name == "nt":
        import ctypes
        from ctypes import wintypes

        class Counters(ctypes.Structure):
            _fields_ = [("cb", wintypes.DWORD), ("faults", wintypes.DWORD)] + [
                (name, ctypes.c_size_t)
                for name in ("peak", "current", "q1", "q2", "q3", "q4", "private", "peak_private")
            ]

        counters = Counters()
        counters.cb = ctypes.sizeof(counters)
        read = ctypes.windll.psapi.GetProcessMemoryInfo
        read.argtypes = [wintypes.HANDLE, ctypes.POINTER(Counters), wintypes.DWORD]
        if not read(int(process._handle), ctypes.byref(counters), counters.cb):
            raise ctypes.WinError()
        return counters.peak / 2**20, counters.private / 2**20
    with open(f"/proc/{process.pid}/status") as status:
        fields = dict(line.split(":", 1) for line in status)
    return tuple(int(fields[key].split()[0]) / 1024 for key in ("VmHWM", "RssAnon"))


def main():
    binary = os.path.abspath(sys.argv[1])
    with tempfile.TemporaryDirectory() as home:
        env = dict(os.environ, NUNTIUS_HOME=home)

        def median(args, runs, stdin=None):
            times = []
            for _ in range(runs):
                started = time.perf_counter()
                subprocess.run([binary, *args], input=stdin, env=env, check=True,
                               stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
                times.append((time.perf_counter() - started) * 1000)
            return round(statistics.median(times), 1)

        result = {
            "binary_bytes": os.path.getsize(binary),
            "version_ms": median(["version"], 15),
            "mcp_initialize_ms": median(["mcp"], 15, INITIALIZE),
            "info_ms": median(["info", "--json"], 5),
        }
        server = subprocess.Popen([binary, "mcp"], env=env, stdin=subprocess.PIPE, stdout=subprocess.PIPE)
        for i in range(200):
            server.stdin.write(b'{"jsonrpc":"2.0","id":%d,"method":"tools/list"}\n' % i)
            server.stdin.flush()
            server.stdout.readline()
        peak, private = memory(server)
        server.stdin.close()
        server.wait()
        result["mcp_peak_mib"], result["mcp_private_mib"] = round(peak, 1), round(private, 1)
    print(json.dumps(result, indent=2))


if __name__ == "__main__":
    main()
