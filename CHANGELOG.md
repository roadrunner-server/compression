# Changelog

## 6.0.0 (2026-12-15)

### 🎯 Core

- ✨ The **HTTP compression middleware** supports Zstandard, Brotli and gzip. Replace `gzip` and `zstd` in `http.middleware` with a single `compression` entry. See [PR #1](https://github.com/roadrunner-server/compression/pull/1) and [RoadRunner #1322](https://github.com/roadrunner-server/roadrunner/issues/1322).
- ✨ The middleware selects the enabled **encoding** with the highest positive quality value in `Accept-Encoding`. If values match, it prefers `zstd`, then `br`, then `gzip`. Use `http.compression.encodings` to change the order or limit the available encodings. See the [configuration examples](https://github.com/roadrunner-server/compression#configuration).
- 🐛 The middleware preserves the original response bytes for **digest headers and trailers**. It skips compression for `Content-Digest` and `Repr-Digest` headers, and for either digest or `ETag` declared as a trailer before the first body write. For compressed responses, it removes the original `Content-Length`, `ETag` and `Accept-Ranges`. See [response behavior](https://github.com/roadrunner-server/compression#response-behavior), [commit `6a956a2`](https://github.com/roadrunner-server/compression/commit/6a956a2172f56f0591b78aa2ad30c40e68359669c095eec9e2df10ee0fb10c07) and [commit `709141f`](https://github.com/roadrunner-server/compression/commit/709141fbd737dc20ebfae37cd99b89232dea8ee81a6211fca41cc29c612ca0d7).
