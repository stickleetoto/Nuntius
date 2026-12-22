#!/usr/bin/env python3
"""Measure memory and CPU time of an idle hub and one reporting device.

Usage: python3 scripts/measure_hub.py path/to/nuntius [seconds]
Both processes run on loopback with a temporary state directory. The device
reports every 30 seconds, so the default of 45 seconds covers at least one report.
"""
import json
import os
import re
import subprocess
import sys
import tempfile
import time

from measure import memory


def cpu_seconds(process):
    if os.name == "nt":
        import ctypes
        from ctypes import wintypes

        times = [wintypes.FILETIME() for _ in range(4)]
        read = ctypes.windll.kernel32.GetProcessTimes
        read.argtypes = [wintypes.HANDLE] + [ctypes.POINTER(wintypes.FILETIME)] * 4
        if not read(int(process._handle), *map(ctypes.byref, times)):
            raise ctypes.WinError()
        return sum((t.dwHighDateTime << 32) + t.dwLowDateTime for t in times[2:]) / 1e7
    with open(f"/proc/{process.pid}/stat") as stat:
        fields = stat.read().rsplit(")", 1)[1].split()
    return (int(fields[11]) + int(fields[12])) / os.sysconf("SC_CLK_TCK")


def main():
    binary = os.path.abspath(sys.argv[1])
    seconds = int(sys.argv[2]) if len(sys.argv) > 2 else 45
    with tempfile.TemporaryDirectory() as root:
        def env(name):
            return dict(os.environ, NUNTIUS_HOME=os.path.join(root, name))

        def run(name, *args, stdin=None):
            return subprocess.run([binary, *args], input=stdin, env=env(name), check=True,
                                  stdout=subprocess.PIPE, stderr=subprocess.DEVNULL).stdout

        run("hub", "hub", "init")
        hub = subprocess.Popen([binary, "hub", "serve", "--listen", "127.0.0.1:0", "--enroll-listen", "127.0.0.1:0"],
                               env=env("hub"), stderr=subprocess.PIPE)
        device = None
        try:
            address = None
            while address is None:
                address = re.search(rb"enrollment +(\S+)", hub.stderr.readline())
            code = run("hub", "hub", "code", "device")
            run("device", "agent", "enroll", address.group(1).decode(), stdin=code)
            device = subprocess.Popen([binary, "agent", "run", "--interval", "30s"], env=env("device"), stderr=subprocess.DEVNULL)
            time.sleep(seconds)
            result = {"seconds": seconds, "reports": json.loads(run("hub", "hub", "nodes", "--json"))[0]["reports"]}
            for name, process in (("hub", hub), ("agent", device)):
                peak, private = memory(process)
                result[name] = {"peak_mib": round(peak, 1), "private_mib": round(private, 1), "cpu_s": round(cpu_seconds(process), 3)}
            print(json.dumps(result, indent=2))
        finally:
            for process in (device, hub):
                if process:
                    process.kill()
                    process.wait()


if __name__ == "__main__":
    main()
