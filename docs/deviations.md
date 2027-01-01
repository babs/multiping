# Logged deviations

- `selfupdate.go`: Release integrity is verified against `multiping.sha256sum` from the same GitHub release rather than an out-of-band minisign public key; signing keys and release signing workflow are outside the refresh scope.
- `selfupdate.go`: Compressed and decompressed `.xz` streams are bounded to 64 MiB before `selfupdate.Apply`, but `github.com/ulikunitz/xz` does not expose a maximum LZMA2 dictionary cap in `ReaderConfig` (`lzmafilter.go` grows the dictionary to the header value).
- `selfupdate.go`: Uses a dedicated `maxBytesReader` over `io.Reader` instead of `http.MaxBytesReader` or bare `io.LimitReader` so oversized streams return an explicit size error rather than a generic checksum mismatch.
- `pingwrapper.go`: `parseTarget` rejects unbracketed `tcp://::1:80` and ports on `ip*://` targets (previously tolerated by the permissive regex) to match documented CLI usage.
- `main.go`: In `-q -s`, if the only `ping` process exits before the 2s timeout threshold (e.g. killed or `-c N`), `multiping` exits with status `1` before logging `up to down`.
- Tests: Compressed body limit wiring, `newUpdateHTTPClient` wiring in `selfUpdate`, interactive `wh.Errors()` branch, and TCP `onFatal` wiring are verified by integration/manual runs rather than dedicated unit mocks.
