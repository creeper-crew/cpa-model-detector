# Third-party components

- Model attribution and challenge generation: [Ikaleio/lm-detector](https://github.com/Ikaleio/lm-detector), MIT. Go module pinned to `v0.2.1-0.20261103125945-f920cfe2ff0b` (commit `f920cfe2ff0bab94989ce01ac061e21425b6e321`). Its original LICENSE accompanies the reference data package and remains in the Go module dependency.
- C ABI layout and integration protocol based on [router-for-me/CLIProxyAPI v8.0.29](https://github.com/router-for-me/CLIProxyAPI/tree/v8.0.29), MIT. This plugin does not include the CPA application or other CPA plugins.
- SQLite through modernc.org/sqlite, BSD-3-Clause; dependency LICENSE files are included in the release notices directory.
- github.com/klauspost/compress, BSD-3-Clause; gopkg.in/yaml.v3, MIT/Apache-2.0. Other transitive dependency licenses are included in the release.

FAswitch was inspected to understand its detection workflow. No proprietary FAswitch code, UI, or binaries are included. The ciallo → wait → fingerprint workflow is independently implemented; its broader reference bank and scoring are from lm-detector.
