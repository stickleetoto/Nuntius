# ADR 0001: Exchange observations as files with random device IDs

Status: accepted in v0.6.0

## Context

Comparing devices needs a stable way to tell them apart and a common data format. v0.6 must not open a port, and later versions will send the same data to a hub.

## Decision

- A device gets a random 128-bit ID on first registration. It is stored in `node/identity.json` and never derived from a MAC address, serial number or host name.
- Names and groups live only in each reader's registry. An export does not contain the sender's chosen name.
- One observation is one self-contained JSON file. v0.7 sends the same document over the network.
- The builder copies an explicit list of fields. A new collector field stays out of exports until someone adds it there.
- State stays in small JSON files. Writes go to a temporary file, are flushed, then renamed. An operating system lock covers each read-modify-write cycle and disappears with the process that held it.

## Consequences

- Two devices with the same host name stay separate.
- Copying the Nuntius directory to another machine, for example by cloning an SD card, copies the ID. Remove `node/identity.json` on the clone before registering it.
- A damaged identity or registry file stops node commands with an error. It is never replaced automatically, because that would silently create a different device. A damaged observation or comparison is skipped with a warning and stays on disk.
- Each device keeps the newest 1,000 observations and 100 comparisons. A directory listing of 1,000 entries takes 2–3 ms on the reference PC, so no database is needed yet. Long-term storage is a v1.1 topic.
