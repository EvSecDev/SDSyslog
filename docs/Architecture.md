# Architecture/Design Specification

This document covers the architecture and design specific to this implementation of the protocol.

For details about the protocol, see `Protocol.md`.

The goal:

- Implement the protocol in a system to transport log messages securely across a network
- Prioritize message integrity and total message throughput

## Overview

![diagram](architecture_diagram.png "Architecture Diagram")

## Sending Mode

### Sending Pipeline

Stage 1 - Listener (fixed - no scaling)

- One thread started per input type
  - File
  - Journald
- Reads any metadata (if any) from the specific source and attaches to message.
- Parses message text and extracts relevant metadata into common format
- Pushes to the standard central assembly queue

Stage 2 - Assembler (dynamic scaling)

- Reads from the central assembly queue pair (standard and priority lanes)
- Constructs fragmented messages conforming to output transport protocol
- Serializes and encrypts fragments
- Pushes fragments to the matching central sender queue (non-blocking)

Stage 3 - Senders (dynamic scaling)

- Reads fragments from the center sender queue pair (standard and priority lanes)
- Blocks until packet can safely be enqueued at the OS-level
- Paces standard-lane writes with the shared token bucket (priority lane unpaced)
- Sends fragments to configured destination

### Sending Queues

Every stage boundary is a pair of shared ring buffer queues: a standard lane
and a priority lane. Workers block on either queue and pop whichever yields
first (priority wins ties).

- Priority producers: heartbeats and internal (self-)log messages.
- Regular producers: all ingest sources.
- A priority message is never delayed behind standard traffic. A sustained
  priority stream could starve the standard lane - accepted, since priority
  traffic is roughly one message per minute plus sparse internal logs.

Stage 1 to Stage 2 is a shared ring buffer queue pair.

- Contains the common format log message text and metadata.
- Blocking for file/journal sources on producer side.
- Non-blocking for syslog sources on producer side.
- Blocking for consumer side.

Stage 2 to Stage 3 is a shared mostly-unbounded queue pair.

- Contains raw byte slices of actual packet payload.
- High memory usage/disk usage to ensure messages are not dropped unless absolutely necessary for system stability.
- Fragments are buffered here until they can be safely sent across the network.
  - Safe defined as interfaces are up, and OS-level buffers can accept messages.
- Messages shall be buffered in memory until reaching a high water mark, then buffered on disk.
- High-water watcher shall ensure that the program shall not consume all system memory (triggering oom killer).
  - Disk queue shall be bounded and then dropped when exceeding bounds.

#### Rate Limiting

Standard-lane packet writes are paced by a token bucket shared across all
output workers (the cap is the total send rate). The priority lane is never
paced.

## Receiving Mode

Deadline definition can be found in `Protocol.md`.

### Processing Pipeline

![diagram](pipeline.png "Pipeline Diagram")

Stage 1 - Listeners

- Reads packets from network (scaled horizontally via port reuse)
- Conducts pre-validation checks in order:
  - Discards if payload is not the protocol's minimum length
  - Peeks first byte to validate crypto suite ID (discards immediately if invalid)
  - Discards if ephemeral public key in packet has been seen within defined time window
- Pushes transport payload into queue

Stage 2 - Processors

- Reads payloads from queue
- Marks processing begin time
- Deconstructs and validates byte payload:
  - Parsing/Validation of outer payload
  - Decryption of the inner payload
  - Parsing/Validation of inner payload
- Discards validated payload when timestamp is outside configured allowed time window
- Choose a destination shard: Hash of source IP, host ID, log ID weighted against the current number of shards (HRW)
- Fragment is pushed into a bucket within the shard
  - Processing start time for each newest fragment is attached to each bucket (every time)
  - When the seq == seqmax has been reached for a given bucket, the bucket is considered filled
  - Then it puts the 'filled' shard bucket key into a FIFO channel for that shard

Stage 3 - Assemblers

- Separate watcher thread is started per assembler/shard to evaluate bucket deadlines on a polling basis - marks buckets as complete if they exceed deadline
- Blocking read on the shards' bucket key FIFO queue waiting for 'filled' buckets
- Upon receiving a 'filled' bucket key, the assembler will defragment the messages in the bucket:
  - Validate all fragments are equal
  - Sort partial messages into order
  - Combined messages into single message inserting placeholder text where there are missing sequence numbers
  - Place final messages into central output worker queue

Stage 4 - IOWorker

- Removes events from central queue
- Copy send to each destination by external source(s):
  - File
  - Journald
  - Beats (Lumberjack)
- Pushes events to configured external source(s)

### Receiver Queues

Stage 1 to Stage 2 will share a single queue and operate on a lock-free ring buffer.

Stage 2 to Stage 3 is a sharded queue with one assembler for each shard (and deadline evaluator).

- Shard - Containing:
  - Buckets keyed on unique identifiers
  - Assembler bucket key queue (first-in first-out)
- Bucket - Containing:
  - All message fragment objects

Stage 3 to Stage 4 will share a single queue and operate on a lock-free ring buffer.

Note: all metric variables within queue objects are atomic read/write to allow for lock-less metric gathering.

## Shutdown Sequence

If the program is being shutdown (internally or external signal):

Receiver:

- If on Linux (eBPF supported):
  - Mark sockets as draining to prevent additional packets from being read
- Wait for OS socket buffers to empty
- Close all listener sockets
- Manager issues cancel to listener workers
- Manager waits for listener workers to exit
- Walk through each stage:
  - Watch inbox queue until empty
  - Issue cancel to worker(s)
  - Wait for worker to exit

Sender:

- Manager issues cancel to reader workers
- Manager waits for workers to exit
- Reader workers save read positions in state file
- Reader workers exit
- Walk through each stage:
  - Watch inbox queue until empty
  - Issue cancel to worker(s)
  - Wait for worker to exit

## Input/Output Modules

All external sources for both sending and receiving are located under `internal/iomodules`.

Each sub-package represents a distinct source (like a specific protocol or system).

These modules are used *explicitly* in the receiving daemon code at `internal/receiver/output`, and in the sender code at `internal/sender/ingest`.

Explicit use is (for now) required due to the vastly different configurations each module can have for its `NewOuput() / NewInput()` package function.

The interface that must be satisfied is located in `internal/iomodules/types.go`.

The generic interface (with fairly permissive public methods) allows for easy integration with external sources for both sender and receiver.

Note: Even though these modules are not run concurrently with each other (multiple inputs/multiple outputs), they must still remain concurrent/multi-process safe.
This is to maintain the continuity of operation during in-place upgrades (where two processes could be writing (different messages) to the same output).

## Self Updater

The program can self update without dropping any traffic by starting a temporary process to continue processing messages while the primary process replaces itself.

Two-Stage Hot Swap Process:

- Primary_Process     - Receives signal SIGHUP
- Primary_Process     - Start inter-process fragment receiver (FIPR)
- Primary_Process     - Create communication pipe
- Primary_Process     - Signal handler starts Temp_Process (child) with shared pipe via environment variable (for FD number)
- Primary_Process     - Wait for Temp_Process to signal it is fully started with Read pipe
- Temp_Process        - Start daemon
- Temp_Process        - Daemon startup complete
- Temp_Process        - Start inter-process fragment receiver (FIPR)
- Temp_Process        - Send readiness signal to Primary_Process (parent)
- Primary_Process     - Receives Temp_Process readiness signal
- Primary_Process     - Set update environment variable with Temp_Process PID for next in-place program
- Primary_Process     - Start shutdown process
- Primary_Process     - Daemon shutdown succeeds
- Primary_Process     - Right before normal os exit, re-exec self with new binary file from disk
- Primary_Process_New - Start all components
- Primary_Process_New - All components successfully started
- Primary_Process_New - Check for update environment variable
- Primary_Process_New - Update environment variable exists
- Primary_Process_New - Start inter-process fragment receiver (FIPR)
- Primary_Process_New - Get update env var value (Temp_Process pid)
- Primary_Process_New - Send signal SIGTERM to Temp_Process PID
- Temp_Process        - Receive SIGTERM signal
- Temp_Process        - Starts normal shutdown procedure
- Primary_Process_New - Wait with timeout for Temp_Process to exit
- Temp_Process        - Process exits
- Primary_Process_New - Stop inter-process fragment receiver (FIPR)
- Primary_Process_New - Notifies systemd READY (if under systemd)
- Primary_Process_New - Continues on as normal

## Encryption

Ephemeral private keys are generated randomly on the sender and used in conjunction with a pre-shared receiver public key to created a shared secret.
The shared secret shall be used in conjunction with a key derivation function to generate a secure symmetric encryption key.
Symmetric encryption key will be used to encrypt the payload.

Cipher suite ID, Ephemeral public key, and the symmetric encryption cipher nonce, are sent over the wire.

Receiver side will use the received ephemeral public key and it's persistent private key to recreate the shared secret.
The shared secret will be put through the same key derivation function to recreate the symmetric encryption key.
Symmetric encryption key will be used to decrypt the payload.

## Heartbeats

Heartbeat packets are sender-initiated packets carrying information about the number of packets sent to the receiver and at what interval to detect sender or network failures.

### Protocol

Any messages constructed from an io module shall not have double underscore prefixes (known as a reserved key) in their key names `__`.
Any reserved key name from an io module shall be removed and the message allowed.

All received messages that contain any key with a reserved key shall not be delivered to an io module.
Any message containing a reserved key that is not known shall be discarded.

All heartbeat packets shall contain at least the following fields:

| Field           | Type   | Description                                                                                               |
|-----------------|--------|-----------------------------------------------------------------------------------------------------------|
| __d3-heartbeat  | bool   | Primary identifier of heartbeat packet (value is always true)                                             |
| intervalSeconds | int64  | Seconds the sending host is configured to send heartbeats on (1 to 43200)                                 |
| packetCount     | uint64 | Number of packets the sending host sent within the interval (inclusive of the last heartbeat packet sent) |

Heartbeat packets reporting an interval greater than 43200 seconds (12 hours) shall be rejected by receivers.
Senders shall clamp the configured interval to a maximum of 12 hours.

### Behavior

Heartbeats shall not be sent nor received if a valid signature is not present in the packet.

Heartbeats shall be always sent with only 1 byte of data in the packet payload. Receivers must reject empty payloads.

Receivers shall always drop heartbeat packets without a signature or without a valid known signature.
Senders shall reject the startup of the program if the configuration has heartbeats enabled but no signing key.

Receivers shall discover heartbeats automatically upon the receipt of the first heartbeat from a valid sender.
Receivers shall persistently record, in a durable location, said host as having heartbeats enabled and the interval in the context field.

Receivers shall not permit removing or altering the heartbeat status of any sender during runtime.
Receivers shall look for and ingest the persistent record of heartbeat-enabled hosts on every startup and reload.

### Sender Death Detection

Receivers shall have a deadline per sender calculated as the time of the last received heartbeat, plus the initially reported interval multiplied by the configured missing-interval count, plus the current packet deadline.

The current packet deadline is the receiver's fragment assembly deadline, which varies dynamically under load.
All deadline calculations shall use the receiver's processing clock; the sender's packet timestamp field is not trusted.

Any sender, after having sent at least one heartbeat, that does not deliver a heartbeat packet before the deadline shall be reported via an internally generated log message.

Log shall report the hostname, the total amount of time since the last heartbeat, and the exact timestamp of the last heartbeat.

Contiguous missing heartbeat packets shall generate dead host log messages with an exponential backoff by count of missing intervals: the first message is issued at the deadline, and each subsequent message is issued when the count of missing intervals reaches twice the count at the previous message.

Maximum time between dead host log messages shall not exceed 24 hours.

The persistent record shall include, per host, the time of the last heartbeat received. A host ingested from the persistent record shall base its deadline on the recorded last-heartbeat time; a host whose deadline has already elapsed at ingestion shall be reported dead at the first detector cycle.

If the receiver process is lost without a final state flush (crash), the ingested last-heartbeat time may be stale by up to the state flush interval; a live host may therefore produce a single spurious dead host report after restart, cleared by its next heartbeat.

A sender missing a single heartbeat while the missing-interval count is configured to 1 shall be reported dead until its next heartbeat arrives; operators who wish to tolerate sporadic heartbeat loss shall configure a missing-interval count of 2 or greater.

Dead host log messages shall only be stopped once a heartbeat packet is received from said host or the host is removed from heartbeat status and the receiver is reloaded.

### Packet Loss Detection

Receivers shall evaluate packet loss per sender upon the arrival of each heartbeat from a known sender.

Loss measurement relies on the following foundational assumption: a packet written by the sender shall not be counted by the receiver later than one heartbeat interval after it was written.

A packet delayed by more than one interval is practically impossible on supported links and is rejected by the receiver's replay protection and message validity windows; such a packet, if it were ever counted, would fall outside the measurement window and be counted as loss.

Under this assumption, a packet written during an interval is counted during that interval or the next one.

Consequently, at any heartbeat, every packet written before the previous heartbeat has already been counted (or lost), while packets written during the current interval may still be in flight.

Receivers shall maintain, per sender, a rolling window of the most recent K+1 heartbeats (K is a fixed constant of 4).

Upon the arrival of a new heartbeat, loss shall be evaluated over the span of the K intervals ending at the previous heartbeat:

- Expected: the sum of the packet counts reported by the K most recent heartbeats preceding the current one, i.e., every heartbeat in the window except the oldest.
- Observed: the number of packets the receiver has counted for the sender since the time of the oldest heartbeat in the window, i.e., the current count minus the count recorded at that heartbeat.

The span excludes the current (most recent) interval, whose packets may not yet have arrived, and the oldest window heartbeat, whose role is to provide the observation baseline.

The interval preceding the baseline may contribute late arrivals to the observed count; together with the interval boundary this guarantees that measured loss never exceeds true loss.

The under-report is bounded by the number of packets in flight at the baseline moment (at most one interval's worth of traffic) plus one heartbeat packet; for a shallow pipeline the measurement is exact.

A sender shall not produce a loss evaluation until its window contains at least two heartbeats. The first heartbeat from a newly registered sender establishes the observation baseline only; its reported count is excluded from subsequent expected sums.

The first span evaluated for a sender ingested from the persistent record is the interval between the recorded last-heartbeat time and its first post-restart heartbeat, evaluated upon the arrival of its second post-restart heartbeat.

The persistent record shall include, per host, the count of packets received since the last heartbeat at the time of the last flush, such that loss measurement is continuous across receiver restarts.

Loss in a given interval shall be reported no earlier than the heartbeat following the end of that interval (one-interval detection latency).

Loss for the span shall be calculated as one minus observed divided by expected, clamped to the range 0 through 1. A span whose expected count is zero shall not produce a loss evaluation.

A span shall be reported via an internally generated log message when its loss meets the configured threshold.

A threshold of 0 disables loss detection.
A threshold of 1 is a sentinel meaning "any loss": a span with at least one unaccounted packet shall be reported.
A threshold greater than 1 is a literal percent.

A span is reported when its loss is greater than or equal to that percent.
One message shall be produced per evaluation without backoff.

Log shall report the hostname, the span duration, the expected packet count, the observed packet count, and the resulting loss percentage.

Packet loss is measured as sent versus accepted: packets the receiver drops before assembly (replay protection, invalid signature, oversize) count as loss.

A lost heartbeat widens the following evaluation span; loss attributable to the lost heartbeat's own interval is not reported (bounded to a single interval).
A delayed heartbeat produces zero loss for its widened span.

The arrival that resolves a dead host alert shall log a recovery message.
A lateness-only arrival reports the deadline overrun.
Intervals lost entirely are reported as absorbed, unreported loss.
