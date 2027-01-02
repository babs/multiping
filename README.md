<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/logo-dark.svg">
    <source media="(prefers-color-scheme: light)" srcset="assets/logo-light.svg">
    <img src="assets/logo-dark.svg" alt="multiping logo" width="72" height="72">
  </picture>
</p>

<h1 align="center">multiping</h1>

<p align="center">
  <a href="https://github.com/babs/multiping/blob/master/LICENSE"><img src="https://img.shields.io/github/license/babs/multiping" alt="License"></a>
  <a href="https://github.com/babs/multiping/releases/latest"><img src="https://img.shields.io/github/v/release/babs/multiping" alt="Latest release"></a>
</p>

`multiping` is a CLI tool to monitor several targets at once using ICMP pings or TCP probing, with optional logging of state transitions to a file.

## Demo

Example with an `unstable-server` that flaps every 6s and a few other targets:

`multiping localhost unstable-server tcp://google.com:80 tcp://[::1]:22`

![Demo01](https://raw.githubusercontent.com/babs/multiping/master/_demo/demo-001.svg)

If you use a unix-like shell, you can take advantage of shell expansion for ranges:

`multiping 192.168.0.{1..10}`

## Documentation

See `multiping -h` for detailed information.

Available probing methods:
- pure Go ping (`pro-bing`, default)
- OS `ping` command, via a background process
- TCP (partial S/SA/R via `tcp-shaker` or full handshake depending on the OS)

### ping

Pure Go is the default option. For unprivileged users ([see Linux notes](#linux-notes-on-pure-go-ping)), the system `ping` command (usually available with capabilities or setuid) can be used with the `-s` flag. Privileged mode (default when running as root or on Windows) can be enabled with `-privileged`.

On the pure Go implementation, ICMP packet size can be specified with `-size`. The do-not-fragment bit is set only on Linux (which limits `-size` MTU probing on other platforms). The given size excludes the IP and ICMP headers (28 bytes for IPv4, 48 bytes for IPv6; common MTU limits are `1472` / `8972` for IPv4 and `1452` / `8952` for IPv6). `-size` has no effect with `-s`; use `-ping-options` and refer to your system `ping` manual.

Hints can be given about address family resolution using `ip<family>://`: `ip://` is the default, `ip4://` forces IPv4, and `ip6://` forces IPv6. Example:
- `google.com` is equivalent to `ip://google.com`
- `ip4://google.com` forces resolution of `google.com` as IPv4
- `ip6://google.com` forces resolution of `google.com` as IPv6

### TCP probing

For TCP probing, on Linux, S/SA/R probing is used to probe TCP ports without triggering an `accept` on the listening application. If an intermediate device performs SYN proxying, the result may not reflect the target host.
On macOS, BSD, and Windows, a complete TCP handshake is performed.

TCP probing syntax examples:
- `tcp://google.com:80`
- `tcp://192.168.0.1:443`
- `tcp://[::1]:22`

As with `ip://`, `tcp://` supports address family hints:
- `tcp4://google.com:80` forces IPv4 resolution
- `tcp6://google.com:80` forces IPv6 resolution

### Transition logging

Transition logging can be enabled with `-log filename`.
Only real state transitions after startup are logged (a target already reachable at startup does not emit an initial `down to up` event).
Each line is a JSON object with:

* `Timestamp` (string): timestamp
* `UnixNano` (int64): timestamp in nanoseconds
* `Host` (string): host as given on the command line, scheme included (`tcp4://` and `tcp6://` are normalized to `tcp://host:port`)
* `Ip` (string): resolved IP address
* `State` (bool): `true` if alive, `false` if timed out
* `Transition` (string): `"down to up"` or `"up to down"`

### Quiet mode

`-q` disables the live terminal display, useful together with `-log`. Per-target errors (such as a system `ping` process exiting under `-s`) are printed once to `stderr`, and `multiping` exits with status `1` once every target has failed.

In both interactive and quiet modes, `multiping` exits with status `1` immediately if a pure-Go ICMP or TCP prober hits a fatal error or if transition logging fails.

### Self update

Starting with `v1.2.0`, `multiping` can self-update from GitHub releases with the `-update` flag. Versions after `v1.5.3` verify downloads against `multiping.sha256sum` before replacing the binary.

## Linux notes on pure Go ping

When running unprivileged, you may need to allow unprivileged UDP ICMP sockets via sysctl:
```bash
sysctl -w net.ipv4.ping_group_range="0 2147483647"
```

You can also grant `cap_net_raw` to the binary to use `-privileged`:
```bash
sudo setcap cap_net_raw=+ep /path/to/your/compiled/binary
```

## Source

GitHub repository: https://github.com/babs/multiping

### Libraries used

* https://github.com/pterm/pterm
* https://github.com/prometheus-community/pro-bing
* https://github.com/tevino/tcp-shaker
* https://github.com/minio/selfupdate
* https://github.com/ulikunitz/xz
* https://github.com/google/shlex
