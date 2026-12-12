# RoadRunner HTTP compression

The `compression` middleware selects Zstandard (`zstd`), Brotli (`br`), or gzip (`gzip`) for each HTTP response. It uses pure Go and supports builds with `CGO_ENABLED=0`.

## Configuration

Include `github.com/roadrunner-server/compression/v6` in your RoadRunner build. Register `&compression.Plugin{}` with Endure alongside the configuration, server, and HTTP plugins.

Add `compression` to the HTTP middleware list. Use one compression middleware so it can compare all client preferences.

```yaml
http:
  middleware: [compression]
```

By default, the plugin enables `zstd`, `br`, and `gzip`, in that order. To select a subset or change the order, set `http.compression.encodings`:

```yaml
http:
  middleware: [compression]
  compression:
    encodings: [br, zstd]
```

This example disables gzip. If the client accepts `br` and `zstd` equally, the plugin selects `br`. If the client sends `Accept-Encoding: br;q=0.5, zstd;q=1`, the plugin selects `zstd`. An empty list, a duplicate, or an unknown encoding causes a startup error.

## Response behavior

- The plugin selects the enabled encoding with the highest positive quality value in `Accept-Encoding`. If values are equal, it selects the first matching encoding in the configured list. If the client repeats an encoding name, the first value for that name applies.
- A wildcard (`*`) applies only to encodings the client did not name. A value of `q=0` excludes an encoding.
- If the header is absent or no enabled encoding matches, the plugin passes the response through. It does not decode request bodies.
- The normal minimum size is 1,024 bytes. RoadRunner flushes each nonempty worker payload. A flush can start compression below this limit when the worker omits `Content-Length`.
- The plugin skips `HEAD` requests, empty bodies, partial responses, responses with `Content-Encoding`, and content types that `gzhttp` excludes.
- The plugin skips compression for `Content-Digest` and `Repr-Digest` headers. It also skips compression if the worker declares either digest or `ETag` as a trailer before the first body write.
- The plugin adds `Vary: Accept-Encoding`. For compressed responses, it removes the original `Content-Length`, `Accept-Ranges`, and `ETag`. The compressed bytes can change when the worker changes how often it flushes.
- Brotli uses quality 3 and a 256 KiB window. The plugin reuses encoders between responses.

## Tests

Run the unit tests from the repository root:

```sh
env CGO_ENABLED=0 go test ./...
```

The integration tests start RoadRunner and a PHP worker. They require Composer and PHP CLI with the `sockets` extension.

```sh
composer --working-dir=tests/php_test_files install
env CGO_ENABLED=0 go -C tests test ./...
```
