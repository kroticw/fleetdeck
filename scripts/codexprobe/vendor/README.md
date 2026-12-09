# Vendored test-only assets

Nothing here is built into a binary. `scripts/codexprobe/screen.mjs` loads it to replay a terminal stream through a real terminal parser and buffer (`screen_test.go`, `screen_worker_test.go`). The tests skip when node is not on `PATH`.

These files used to live in `web/tests/vendor/`, beside the browser board they were pinned to. Browser mode was removed; they moved here unchanged.

## @xterm/headless 6.0.0

xterm.js's terminal core without a renderer.

| File | Source |
| --- | --- |
| `xterm-headless.cjs` | `https://cdn.jsdelivr.net/npm/@xterm/headless@6.0.0/lib-headless/xterm-headless.js` |
| `LICENSE.xterm` | the xterm.js repository's licence |

Licence: MIT. The npm package declares it (`"license": "MIT"`) but ships no licence file of its own. It is published from the xterm.js repository, whose licence is `LICENSE.xterm`.

It is named `.cjs` so node loads the CommonJS bundle as CommonJS whatever `package.json` is nearby; `screen.mjs` loads it with `createRequire(import.meta.url)`.

### Reproducing this exact set

```bash
version=6.0.0
curl --silent --show-error --location --fail \
  --output scripts/codexprobe/vendor/xterm-headless.cjs "https://cdn.jsdelivr.net/npm/@xterm/headless@${version}/lib-headless/xterm-headless.js"
shasum --algorithm 256 scripts/codexprobe/vendor/xterm-headless.cjs scripts/codexprobe/vendor/LICENSE.xterm
```

Expected digests. The first matches the file inside the registry tarball, not only what the CDN served:

```text
17a90b650cf6b77cce2b98c4063884d43545e4ce177a54b76ccfc906f1aacaed  scripts/codexprobe/vendor/xterm-headless.cjs
b569f629d00f2626a8100df2a1798210535621e42164dfd426a6fe5aac7b0ccd  scripts/codexprobe/vendor/LICENSE.xterm
```
