# Changelog

All notable changes to the CustomDomain™ command line are recorded here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and the project uses [Semantic Versioning](https://semver.org/).

## [Unreleased]

### Fixed
- `verify-release.sh` accepts a good release again. It stopped with an error after the signature and checksum had both passed. The released files were never affected.

## [0.1.5] - 2026-12-25

### Added
- `apps` and `apps get <app_id>` list your applications and show one.
- `keys` lists an application's API keys (never their secrets). `keys create`, `keys rotate <key_id>` and `keys revoke <key_id>` create, replace and revoke keys.
- `webhooks` lists your webhook endpoints. `webhooks create <https_url>` adds one, `webhooks test <webhook_id>` sends it one signed test event, and `webhooks deliveries` and `webhooks delivery <delivery_id>` show recent delivery attempts and their retries.
- `usage` shows a month's domain usage and your plan.
- Every new command takes `--json` for output a script can read.

### Changed
- Commands that change something send nothing without `--yes`, or `yes` typed in a terminal. A new secret goes to `--env-file` (`CUSTOMDOMAIN_API_KEY` or `CUSTOMDOMAIN_WEBHOOK_SECRET`) or, only with `--show-secret`, to the screen.

## [0.1.4] - 2026-12-18

### Added
- `domain status <domain>` and `logs view <domain>` show a domain's state and log. Both only read.
- `domains list` is the same as `domains`.
- `verify-release.sh <version>` checks a downloaded release: the signature of its checksum file, then the archive.

### Changed
- `domains` lists every connected domain, following the API's pages until the last one.
- Errors from the API end with its request id, so you can quote it to support.
- A plain `http` address is refused before anything is sent, except for this computer. A redirect from `https` to plain `http` is stopped.
- When the API asks for a newer version, the message reads "Please update the CustomDomain™ CLI."
- Release checksums are signed and each archive ships with a bill of materials.
- This repository is a read only mirror of the CustomDomain™ source.

### Fixed
- `-h` or `--help` after a command prints the help and sends nothing; `domain status --help` no longer looks up a domain named `--help`.

## [0.1.3] - 2026-12-15

### Changed
- The readme gains a "Pricing and coverage" section: plans start at $99 a month, no plan has a free trial, and Sandbox stays free for testing. The Homebrew install line is now `brew install --cask custom-domain-app/tap/customdomain`, because the release publishes a cask (macOS only) and no longer a formula. No code change.

## [0.1.2] - 2026-11-13

### Changed
- `customdomain init` asks which application to use when it runs in a terminal and no `--app` is given.

## [0.1.1] - 2026-11-12

### Changed
- The npm package is published as `@customdomain/cli`. Publishing skips versions that are already on npm.

## [0.1.0] - 2026-11-12

### Added
- First release. Commands: `init`, `login`, `logout`, `whoami`, `domains`, `doctor <domain>` and `version`.
- `init` signs you in through the browser, creates an API key for your application and writes it to the project's env file.
- Binaries for macOS, Linux and Windows, and installs through npm and Homebrew.

[Unreleased]: https://github.com/CUSTOM-DOMAIN-APP/customdomain-cli/compare/v0.1.5...HEAD
[0.1.5]: https://github.com/CUSTOM-DOMAIN-APP/customdomain-cli/compare/v0.1.4...v0.1.5
[0.1.4]: https://github.com/CUSTOM-DOMAIN-APP/customdomain-cli/compare/v0.1.3...v0.1.4
[0.1.3]: https://github.com/CUSTOM-DOMAIN-APP/customdomain-cli/compare/v0.1.2...v0.1.3
[0.1.2]: https://github.com/CUSTOM-DOMAIN-APP/customdomain-cli/compare/v0.1.1...v0.1.2
[0.1.1]: https://github.com/CUSTOM-DOMAIN-APP/customdomain-cli/compare/v0.1.0...v0.1.1
[0.1.0]: https://github.com/CUSTOM-DOMAIN-APP/customdomain-cli/releases/tag/v0.1.0
