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
| all | Requirement status comes from a table plus Git | The list cannot claim commits that do not exist |
