[![License: GPL v3](https://img.shields.io/badge/License-GPLv3-blue.svg)](LICENSE.md)

# anon-fb-service

Plumbing shared by the four anon-fb services: the database pool, embedded
migrations, Docker secret files, strict JSON over HTTP and the allow-list logger.

Part of the anonymous feedback system (anon-fb). See the architecture and
crypto protocol spec for the design; decision numbers (D1-D27) refer to it.

## Layout

| Package | Contents |
| --- | --- |
| `secret` | `ReadKey` (raw key of an exact size, such as k_S or k_M) and `ReadPassword` from Docker secret files |
| `db` | `Open`: pgx pool for the service's own role, password from a secret file; `SQLState` and the constraint codes the services act on |
| `migrate` | `Up`: applies embedded `NNNN_name.up.sql` files in order, each in its own transaction under an advisory lock, recorded in `<schema>.schema_migrations` |
| `httpx` | Strict JSON bodies with a size limit (encoding/json/v2), JSON responses and `protocol.APIError` bodies, canonical UUIDs, `Serve` with timeouts and graceful shutdown |
| `logx` | `New`: JSON log lines that keep only allow-listed attributes and never the time |

Each service migrates only its own schema, as its own role, when it starts.
`migrate` and `db` are tested against a real PostgreSQL by anon-fb's
integration tests; the unit tests here use a fake database.

## Development

```sh
make init       # once per clone: install Go tools, enable the commit-msg hook
make vet test   # vet and run the tests
make lint       # golangci-lint
make shellcheck # ShellCheck (native if installed, else Docker)
make fuzz       # run every fuzz target for FUZZTIME (default 30s)
```

## Authors
### Group: Deep Thought
- 267234 Marco Egidio Pusceddu (@MARCO5P)
- 267646 Lorenzo Radice (@ozneroL541)

## License
Copyright (C) 2026 Marco Egidio Pusceddu, Lorenzo Radice

This program is free software: you can redistribute it and/or modify it under the terms of the GNU General Public License as published by the Free Software Foundation, either version 3 of the License, or (at your option) any later version.

This program is distributed in the hope that it will be useful, but WITHOUT ANY WARRANTY; without even the implied warranty of MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the GNU General Public License for more details.

You should have received a copy of the GNU General Public License along with this program. If not, see http://www.gnu.org/licenses/.
