# Decisions

Larger decisions have an ADR in [`docs/adr`](../adr). Smaller ones are listed here.

| Version | Decision | Reason |
| --- | --- | --- |
| v0.6 | [ADR 0001](../adr/0001-file-first-device-exchange.md): exchange files with random device IDs | Comparison works before any port opens |
| v0.6 | Standard library only | Small binary, simple cross-compilation, no supply chain to review |
| v0.7 | [ADR 0002](../adr/0002-private-hub-authority.md): private authority per hub, devices connect out | Works without public names; a hub cannot control devices |
| v0.7 | Separate ports for enrollment and reports | The report port can require a certificate before any HTTP parsing |
| v0.7 | Reports stay in files until v1.1 | One week per device is enough for connection state. v1.1 compares storage engines with measurements |
| v0.7 | The code is read from standard input only | It stays out of the shell history and the process list |
| v0.7 | An expired device certificate does not end the agent, a revocation does | The clock may be wrong, or the user may enroll again while the agent runs |
| v0.8 | [ADR 0003](../adr/0003-icmp-measurement-method.md): the system `ping` stays the default, native ICMP is an option on Windows | Works everywhere without extra rights, and the numbers stay comparable with v0.5 |
| v0.8 | Checks run only for targets registered on the device, and the hub has no message that starts one | A stolen hub must not become a scanner |
| v0.8 | Device comparisons use only the time in which both devices measured, and give no ranking without common data | Different periods would blame the wrong device |
| v0.8 | A closed MCP input does not cancel the running call | Scripts send requests through a pipe and close it before the answer |
| v0.9 | [ADR 0004](../adr/0004-release-signing.md): OpenSSH signatures over the checksum list | Every target system already has the tool, and Nuntius needs no dependency |
| v0.9 | [ADR 0005](../adr/0005-operating-system-services.md): services use saved settings and never start on installation | A service has no command line that a user sees, and starting needs consent |
| v0.9 | `update` works with local files only | Nuntius does not contact any server on its own |
| v0.9 | After an interruption, an update goes back before it goes on | One tested way out is safer than two |
| all | Requirement status comes from a table plus Git | The list cannot claim commits that do not exist |
