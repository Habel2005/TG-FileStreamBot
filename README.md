# TG-FileStreamBot for People Library

This fork requires a private gateway credential and a Telegram user allowlist.
The generated URLs are permanent references for People Library. Direct browser
requests are denied. The original hash is retained for compatibility.

Read the [deployment and rollback guide](SECURITY-DEPLOYMENT.md) before starting.
Use the Dockerfile at the repository root or build with Go 1.26.12 or newer.
The [sample configuration](fsb.sample.env) starts in lockdown and contains no credentials.
For local Compose builds, put settings in a private fsb.env and run
`docker compose up --build` behind a TLS proxy on the same host.

## Credits

- [@celestix](https://github.com/celestix) for [gotgproto](https://github.com/celestix/gotgproto)
- [@divyam234](https://github.com/divyam234/teldrive) for his [Teldrive](https://github.com/divyam234/teldrive) Project
- [@krau](https://github.com/krau) for adding image support

## Copyright

Copyright (C) 2026 [EverythingSuckz](https://github.com/EverythingSuckz) under [GNU Affero General Public License](https://www.gnu.org/licenses/agpl-3.0.en.html).

TG-FileStreamBot is Free Software: You can use, study share and improve it at your
will. Specifically you can redistribute and/or modify it under the terms of the
[GNU Affero General Public License](https://www.gnu.org/licenses/agpl-3.0.en.html) as
published by the Free Software Foundation, either version 3 of the License, or
(at your option) any later version. Also keep in mind that all the forks of this repository MUST BE OPEN-SOURCE and MUST BE UNDER THE SAME LICENSE.
