# Secure Diode Syslog (SDSyslog)

A program to securely transmit and receive log messages across untrusted and/or unidirectional network links.

This program prioritizes unidirectional networking and data confidentiality/integrity to improve upon the UDP syslog protocol (RFC5424).

For technical details about the protocol used (D3P), see `docs/Protocol.md`.
For technical details about this program's architecture, see `docs/Architecture.md`.

Warning: This program is still in development and *may* contain bugs.

## Features

- Unidirectional network support
- Multi-packet payloads (for messages exceeding MTU of a single packet)
- Encrypted payloads
- Robust loss detection (packet loss/sender failure) via heartbeats
- Message input filtering via config driven filters
- Priority send lane: heartbeats and internal logs never queue behind regular traffic
- Sender rate limiting (configurable packets/second)
- Supported inputs:
  - Multiple files
  - Journald
- Supported Outputs:
  - File
  - Journald
  - Beats (lumberjack)

## Installation

Note: Receive mode is currently only supported on Linux.

Steps:

- Copy binary to the desired system
- Assume root privileges for the initial install commands
- For the receiving daemon (if applicable):
  - `./sdsyslog configure --install-receiver`
  - Modify the configuration file to your needs (`/etc/sdsyslog/sdsyslog.json"`)
  - Start the systemd service for the Receiver with `systemctl start sdsyslog`
  - Check for any errors with `journalctl -r -u sdsyslog`
- For the sending daemon (if applicable):
  - `./sdsyslog configure --install-sender`
  - Modify the configuration file to your needs (`/etc/sdsyslog/sdsyslog-sender.json"`)
  - Start the systemd service for the sender with `systemctl start sdsyslog-sender`
  - Check for any errors with `journalctl -r -u sdsyslog-sender`

## Updates

Downloading the new binary and running the installation again will update any files on disk.

It will overwrite and reload most things, but will *not* overwrite the configuration file.

To update the running daemon with zero interruption to traffic, a `SIGHUP` signal will trigger an in-place upgrade.

If running under systemd, you only need to run `systemctl reload sdsyslog`/`systemctl reload sdsyslog-sender`.

Otherwise, a standalone process upgrade can be triggered with the command `kill -HUP <PID>`.

## Uninstallation

Steps:

- WARNING: this PERMANENTLY removes the private key file, configuration file, and any state-saving files
- Assume root privileges for the uninstall commands
- For the receiving daemon:
  - `./sdsyslog configure --uninstall-receiver`
- For the sending daemon:
  - `./sdsyslog configure --uninstall-sender`

## SDSyslog Help Menu

```bash
Usage: ./sdsyslog [subcommand]

Secure Diode System Logger (SDSyslog)
  Encrypts and transfers messages over unidirectional networks

  Subcommands:
    configure   - Setup Actions
    receive     - Receive Messages
    send        - Send Messages
    version     - Show Version Information

  Options:
  -v, --verbosity  Increase detailed progress messages (Higher is more verbose) <0...5> [default: 1]

Report bugs to: dev@evsec.net
SDSyslog home page: <https://github.com/EvSecDev/SDSyslog>
General help using GNU software: <https://www.gnu.org/gethelp/>
```

## Metrics

This program generates and stores internal metrics that are useful for monitoring and diagnostics.
These metrics include:

- Queue sizes (depth and bytes)
- Pipeline stage worker performance (busy time, average/max processing time, in/out counts, etc.)

To access the internal metric registry, set `enableHTTPQueryServer` under `metrics` in the JSON configuration to `true`.

When the daemon is started, a limited HTTP server will also be started on localhost (default port is `18514`).

To get started with this API, grab the HTML docs by querying the root path `curl http://localhost:18514/` for the sender or `curl http://localhost:28514/` for the receiver.

If you happen to run Zabbix, there is a Receiver daemon monitoring template in `resources/zabbix_sdsyslog_receiver_template.yaml`.

## Host Identity Enforcement

An optional additional security feature is the per-host signatures.

This provides authentication for a given hostname and protects against forgery of other senders that possess the primary public key.

To use this feature, you can generate a key pair on the sender:

```bash
sdsyslog configure --create-signing-keys
```

Take the public key and add it to the receiver daemon:

```bash
sdsyslog receive --config /etc/sdsyslog/sdsyslog.json --trust-sender 'sender-hostname|base64-private-key=='
```

Note: if the receiver is not running or it fails, simply reload or restart the receiving daemon

Take the private key and add it to the sender daemon:

```bash
sdsyslog send --config /etc/sdsyslog/sdsyslog-sender.json --write-signing-key <<<"base64-private-key=="
```

Reload the sender daemon:

```bash
systemctl reload sdsyslog-sender.service
```

### Signing Notes

By default, without signatures, all hostnames show up in logs with a prefix of `[UNVERIFIED]`.

If the sender is configured with a signing key but not yet trusted by the receiver, the hostname will have prefix `[UNKNOWN]`.

No prefix will be present when the signature is present, trusted, and verified.

Any attempt by a sender to impersonate a hostname that is already trusted by the receiver will be dropped.

The timestamp of the log message is also included in the signing process.

## Heartbeats

Because the receiving daemon can never query the sending side of a unidirectional link, the sender daemon can periodically emit signed heartbeat packets.

Implementation details are in `docs/Architecture.md`.

The receiving daemon uses these to monitor the health of each sender and raises two kinds of alerts as internal log messages:

- **Dead sender** - a sender that stops delivering heartbeats is reported with its   hostname and the amount of time since its last heartbeat.
- **Packet loss** - each heartbeat reports how many packets the sender has written to   the network since the previous heartbeat. The receiver compares this against the
  number of packets it actually accepted and reports intervals where the loss
  percentage exceeds a configured threshold.

### Requirements

- The sender **must** have a per-host signing key configured (see [Host Identity Enforcement](#host-identity-enforcement)) and its hostname must be trusted by the receiver.

The sender refuses to start with heartbeats enabled but no signing key, and the receiver only tracks senders whose heartbeats carry a valid, trusted signature.

### Sender configuration

```json
{
  "heartbeats": {
    "enabled": true,
    "interval": "1m"
  }
}
```

| Key      | Default | Notes                                                       |
|----------|---------|-------------------------------------------------------------|
| enabled  | false   | Enable heartbeat emission.                                  |
| interval | 1m      | How often a heartbeat is sent. Range: 1 second to 12 hours. |

### Receiver configuration

```json
{
  "heartbeats": {
    "enabled": false,
    "stateDirectory": "/var/cache/sdsyslog/heartbeats",
    "alertThresholds": {
      "missingIntervals": 2,
      "packetLossPercent": 5
    }
  }
}
```

| Key                               | Default                        | Notes                                                                                                                                              |
|-----------------------------------|--------------------------------|----------------------------------------------------------------------------------------------------------------------------------------------------|
| enabled                           | false                          | Enable tracking and alerting                                                                                                                       |
| stateDirectory                    | /var/cache/sdsyslog/heartbeats | Where known senders and their stats are persisted.                                                                                                 |
| alertThresholds.missingIntervals  | 1                              | Dead sender alert after this many consecutive missed heartbeats. 0 disables the alert. Use 2 or greater to tolerate the occasional lost heartbeat. |
| alertThresholds.packetLossPercent | 1                              | Report an interval when measured loss is at or above this percent. 0 disables the alert. 1 is the lowest effective threshold.                      |

### Dead sender alerts

A sender is reported dead once it goes silent for interval*missingIntervals
plus a small assembly grace period.

While the sender remains silent, the alert repeats at increasing intervals, never more often than once every 24 hours.

Alerting stops automatically as soon as the next heartbeat from that sender arrives.

The heartbeat that stops the alert logs a recovery message: late arrivals report their deadline overrun, while senders that missed whole intervals report how many intervals of loss were absorbed into the following span.

To permanently stop tracking a sender that is being decommissioned, see [Removing a sender](#removing-a-sender).

### Packet loss alerts

Loss is measured per sender over a rolling span of recent intervals and evaluated on
every heartbeat.

When an interval's loss meets or exceeds packetLossPercent, the alert reports the hostname, the expected packet count, the observed count, and the resulting loss percentage.

One alert is produced per offending interval.

Note that loss is measured as sent versus accepted: packets the receiver drops before assembly (replay protection, signature verification, oversize) count as loss.

A misconfigured replay window on the receiver will therefore read as high loss.

### State persistence

The receiver persists each known sender (hostname, interval, last heartbeat time, and in-flight packet count) to the state file in stateDirectory, periodically and at shutdown.

On restart, monitoring resumes without a gap: dead sender detection picks up from the recorded last heartbeat time, and loss measurement continues across the restart.

So a sender that was already silent before the restart is still reported.

A sender is added to this file by its first valid heartbeat and is never removed automatically; removing an entry is an operator action.

### Removing a sender

To stop the receiver from tracking a sender that is being decommissioned, tombstone it:

```sh
sdsyslog configure --config /path/to/receiver.json --remove-heartbeat-host <hostname>
```

This records the hostname in a tombstone file in the stateDirectory.

The change takes effect on the next receiver restart or reload (SIGHUP), when the sender is removed from the state file and all dead-sender and packet-loss tracking for it stops.
Its data messages continue to flow through the pipeline.

Tombstoning is one-shot: the entry is consumed once drained.

If the sender later emits another valid heartbeat it is re-registered and tracked again.

Add `--dry-run` to preview the change without writing.

## Input Filtering

The sender daemon JSON configuration has a section for filters.

Anything defined in this section will attempt to match messages from external sources and drop the message if it matches.

Use `sdsyslog configure -c example.json --send-config-template` to generate an example configuration file containing some of these filters.

## Rate Limiting

The sender daemon can cap its outbound packet rate with a token bucket.
The settings live in the `throttling` block of the sender JSON configuration:

- `throttling.enabled` turns on throttling and rate limiting together.
- `throttling.maxPacketsPerSecond` - standard-lane packets per second (default 5000).
- `throttling.maxBurstPackets` - token bucket burst capacity (default 500).

Only standard traffic is paced.
Heartbeats and internal (self-)log messages travel on a priority lane that is never rate limited, so loss detection stays prompt under heavy send load.

Packets that had to wait for a token are reported in the `rate_limited_packets` metric.

## Notes

- Maximum individual log message size is 4GB
- Journal output requires the installation of `systemd-journal-remote` and uses the HTTP configuration of the socket.
  - Logs are written to their own journal file (separate from the main system journal), usually located under `/var/log/journal/remote/`.
- Beats output adds custom fields that are similar, but not the same, as other beats clients (like filebeat).
  - Added fields can be found in the source at `internal/iomodules/beats/write.go`
  - Most of these fields will end up prefixed by `filebeat_` in third party log analysis software.
    - For example, code like below will end up as the field: `filebeat_log_id`

      ```go
      "log": map[string]interface{}{
        "id": msg.LogID,
      }
      ```

- Due to address/port reuse across the Receiver daemon, during scaling and in-place upgrades or shutdowns, there is a slight chance of data loss between when packets are received by the system and when the program reads the data. This is *not* an issue when running the Receiver daemon on a system that supports eBPF.
  - Essentially the program has no way of safely "draining" a go routines associated kernel-level socket buffer before it shuts down (for scaling down and hot swapping).
  - On older non-eBPF Linux kernels, there is no guarantee that this program can make to *not* drop data during these events.
  - During shutdown, the program will attempt to time when the socket is empty to close a listener.
    - On shutdowns, there will be a warning log message when the OS buffer still has bytes left (byte value may or may not be accurate to the total amount left in the buffer).
