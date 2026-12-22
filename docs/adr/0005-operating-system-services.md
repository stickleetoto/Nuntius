# ADR 0005: Use the service manager of each operating system

Status: accepted for v0.9.0

## Context

The agent and hub must survive reboots and crashes, stop cleanly, and never run unless the user asked for it. A refused device must not retry forever.

## Decision

- systemd, launchd and the Windows Service Control Manager run the same commands that a user can run: `nuntius agent run` and `nuntius hub serve`. There is no own supervisor.
- `service install` only registers. `start` and `stop` also decide about the next boot.
- Exit code 78 means a permanent refusal. systemd excludes it from restarts. launchd cannot do that, so the plist sets `NUNTIUS_SUPERVISOR=launchd` and the program then ends with 0. On Windows the service reports a normal stop with the service-specific code 78, while other failures end the process without a report. Windows counts that as a crash and only restarts crashes.
- The definitions come from pure functions with golden tests. The packages contain the same units.
- On Linux a service belongs to the user by default. The system service has its own account and one writable directory. The hub has no capabilities. The agent has `CAP_NET_RAW`, because the `ping` of Debian and Ubuntu does not even start without it, and no packet sockets. Options that need user namespaces are left out of the user unit, because some distributions forbid them there.
- On Windows each service has a virtual account, one privilege and its own folders in a protected directory in `ProgramData`. Every user can create that directory first. Registering therefore refuses links and content of other users, and replaces all rights one file at a time without following links.
- A service of the machine must not run a program that ordinary users can replace. Registering checks the program and every folder above it.
- launchd and Windows keep no bounded log, so the service writes its own and starts over at 1 MiB.
- The Windows part calls `advapi32` through `syscall`, so no dependency is needed.

## Alternatives

- The Windows Task Scheduler needs no service code, but it stops a task by killing it, and it has no clear state for a failed start.
- `sc.exe` can register a service, but it cannot set the environment, and its output is translated.
- Separate Linux accounts for agent and hub would divide them better than hidden folders. They would also need separate state directories, so setting both up on one machine would be harder.
- A `DynamicUser` on Linux changes the owner of the state on each start, which makes setting up a device by hand hard.
- A LaunchDaemon would run before login, but it runs as root unless a separate account exists.

## Consequences

- A Windows service needs an elevated prompt and a program outside the user profile.
- A LaunchAgent runs only while its user is logged in.
- An update stops and starts the service through the same interface and returns to the previous program when the service does not stay up.
