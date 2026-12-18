# Packaging

A release is a `v*` tag on `main`; [`.github/workflows/release.yml`](.github/workflows/release.yml) does the rest. [`native-packages.yaml`](native-packages.yaml) is the packaging configuration for [native-packages](https://native-packages.dev), pinned at 0.16.1 there, in `native-packages.preview.yaml` and in both workflows (update them together; `packaging.yml` pins native-packages' reusable workflow by commit).

## Release

1. Write the release notes at `docs/releases/<version>.md` (`v0.2.0`: `docs/releases/0.2.0.md`) and commit them on `main`. The release workflow refuses a tag without them.
2. Tag the commit and push the tag: `git tag v0.2.0 && git push origin v0.2.0`.

The workflow then:

1. checks that the tag is on `main` and has its notes;
2. runs the tests and builds `takt` for Linux, macOS and Windows on amd64 and arm64 (`script/release-build`), each with what its archive holds;
3. signs the Windows programs and builds the Windows Installer packages (Windows signing, below);
4. signs and notarizes the macOS builds (macOS notarization, below);
5. publishes the GitHub release: the archives (`takt_<version>_<os>_<arch>.tar.gz`, `.zip` for Windows, from `script/release-archive`), the MSIs, `checksums.txt` and its signature `checksums.txt.sig` (Release key, below), with the notes as its description;
6. runs [`.github/workflows/packaging.yml`](.github/workflows/packaging.yml) on the run's own archives: native-packages builds the DEB, RPM, Arch and Alpine packages, attaches them, publishes the DEB, RPM and Arch packages to the signed apt, dnf and pacman repositories at `https://pkgs.plenty.is` (Package repositories, below), and pushes the AUR (`takt-bin`) and Homebrew (`crmne/homebrew-tap`) recipes from `packaging/arch/` and `packaging/homebrew/`. Each destination publishes only when its repository variable is `true`: `PUBLISH_HOSTED`, `PUBLISH_AUR`, `PUBLISH_HOMEBREW`.

## Bundled MXC

The **MXC packages** workflow checks unsigned builds without publishing on a manual run or a change to the adapter on main. The release workflow reuses it and runs `script/release-mxc` for each OS and architecture
using the locked crates.io dependencies in `integrations/mxc`. Linux uses
musl with vendored OpenSSL for MXC’s native TLS support. Install `musl-tools`
on Ubuntu to build locally. Windows statically links the C runtime and also
includes a small probe for the headless sandbox. Signing jobs sign the
Windows helpers and notarize the macOS helpers before embedding them in
Takt, then sign the outer programs as usual.

`script/release-build VERSION OUTPUT HELPERS OS/ARCH ...` reads each
adapter from `HELPERS/OS_ARCH/`. A missing adapter stops the tagged build.
Local Go-only package trials may omit the helpers. Verify the unpacked
release with `takt doctor --mxc` under a clean worker account without a
`TAKT_MXC` override.

## Package repositories

Machines install Takt from their package manager, from the signed repositories at `https://pkgs.plenty.is`, which Takt shares with the other apps published there under the name `plenty`: apt at `/apt`, dnf at `/rpm` and pacman at `/arch`, signed with the OpenPGP key `B0B95BF2B3E883399AD408210F7B5D50F63E25E8`. The `apt`, `dnf` and `pacman` sections of `native-packages.yaml` configure them: native-packages publishes straight into the R2 bucket `pkgs` behind the site (one folder per repository), under a lock, keeping the newest 5 versions of each package, so a worker whose coordinator lags behind the newest release can still get the coordinator's version. Alpine packages are attached to the release only.

native-packages' reusable workflow publishes them when the repository variable `PUBLISH_HOSTED` is `true`, for a stable release only, with these repository secrets:

- `NATIVE_PACKAGES_GPG_KEY`: the repositories' OpenPGP secret key, ASCII-armoured (`NATIVE_PACKAGES_GPG_PASSPHRASE` too if it has a passphrase).
- `AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY`: an R2 API token with Object Read & Write on the `pkgs` bucket alone.

The packages depend on Docker and git, each in the name its distribution packages it, so a machine with Docker's own packages keeps them: `docker.io | docker-ce` and `git` for DEB, `(moby-engine or docker-ce or docker)` and `git` for RPM (Fedora's, Docker CE's and openSUSE's Docker), `docker`, buildx and `git` for Arch and Alpine. DEB and RPM recommend buildx (`docker-buildx`, or Docker CE's `docker-buildx-plugin`) and Compose rather than depend on them, as Debian 12 has no `docker-buildx`; apt, dnf and zypper install recommendations by default. The AUR recipe names the Arch package's. Their script after an install or upgrade (`packaging/postinstall.sh`) prints nothing unless someone has to act.

## Release key

A worker that nothing else installed (a Mac without Homebrew, Windows, a copy the installer made) replaces itself with a release's build only when the release's `checksums.txt` carries an Ed25519 signature made with the release key, whose public half each build carries in `internal/selfupdate/update-public-key.hex`. While that file is empty, releases go out unsigned and such workers say they can't update to them; once it names a key, the release workflow signs `checksums.txt` with the secret `TAKT_UPDATE_SIGNING_KEY` (the private key as PKCS#8 PEM) and fails without it. Make the key once as native-packages' guide "Release signatures and attestations" says, commit its public half, and keep the private half in that secret and a backup outside GitHub, never in a repository. Keep it for good: builds trust only the key they carry, so a new key reaches workers only through a build signed with the old one, or a fresh install.

## Prereleases

A tag with a `-` (`v0.1.0-rc.1`, `-alpha.N`, `-beta.N`) runs the same workflow as a prerelease: everything is built, signed and notarized, and the GitHub release is marked a prerelease. Its notes are `docs/releases/0.1.0-rc.1.md` if committed, else those of the release it previews (`0.1.0.md`). Its Linux packages are DEB and RPM alone, from [`native-packages.preview.yaml`](native-packages.preview.yaml), attached to the prerelease; native-packages builds a prerelease no Arch or Alpine package or recipe and publishes it nowhere but GitHub, so the AUR, the Homebrew tap, the repositories at pkgs.plenty.is and takt.now never see one. `native-packages.preview.yaml` has no `apt`, `dnf` or `pacman` section on purpose. Both configurations share the packages' metadata in [`packaging/nfpm.yaml`](packaging/nfpm.yaml). Delete a test prerelease with `gh release delete v0.1.0-rc.1 --cleanup-tag`.

## The install line

`takt.now/install` ([`install.sh`](install.sh)) installs the `takt` package on Linux from the package repository at `https://pkgs.plenty.is` (`apt/`, `rpm/` for dnf and zypper, `arch/`), signed by the key `B0B95BF2B3E883399AD408210F7B5D50F63E25E8`, which the script pins and checks before trusting a download. On a Mac it runs `brew install crmne/tap/takt`, or installs the release's archive into `/usr/local/bin` without Homebrew. A distribution it has no package manager for gets a refusal that points at the manual steps, never a fallback. The script's prefixes and fingerprint sit together at its top; change them there when the repository moves or its key rotates. `TAKT_PKGS_URL` points it at another repository signed by the same key, for testing. A coordinator serves the same script at `/install.sh`, from its build, and its join line runs it on Linux when the coordinator runs a stable release; a pre-release or development coordinator serves its own build.

To try the packages without publishing anything, run the Packaging workflow by hand with no version: it builds snapshot Linux packages and recipes and keeps them as a workflow artifact.

## Windows signing

Tag releases sign `takt.exe`, `takt-worker.exe` (the windowed build the worker's Scheduled Task runs) and the MSIs with Azure Artifact Signing, as **PlentyLabs UG (haftungsbeschränkt) & Co. KG**, through native-packages: `windows.signing` in `native-packages.yaml` turns it on, `native-packages sign-windows` signs both programs before the zip and the MSI pack them, and `native-packages build` signs each MSI before recording its checksum. Each signature is SHA-256 Authenticode with Microsoft's RFC 3161 timestamp, checked before the job uploads anything. The account is the one Carmine's Windows apps share, managed in `crmne/terraform` (`azure/signing.tf`).

Azure Artifact Signing doesn't run on Arm runners, so the `windows` job runs on x64 and signs and packages both architectures.

No secret is involved. The `windows` job runs in this repository's `windows-signing` environment, which deploys only from `v*` tags, and signs in through GitHub's OIDC token as an Entra app that trusts only that environment and holds the "Artifact Signing Certificate Profile Signer" role on the account. The environment's variables, none of them secret, are `AZURE_CLIENT_ID`, `AZURE_TENANT_ID`, `AZURE_SUBSCRIPTION_ID`, `AZURE_SIGNING_ENDPOINT`, `AZURE_SIGNING_ACCOUNT` and `AZURE_SIGNING_PROFILE`.

Without the signing variables, releases build unsigned; with only some of them, the Windows job fails rather than ship unsigned.

A worker joined with an unsigned build makes `takt-worker.exe` itself, from `takt.exe`; a signed one a release installed stays as it is, since patching `takt.exe` would leave it unsigned.

## Windows Installer package

[`packaging/windows/takt.wxs`](packaging/windows/takt.wxs) (WiX 5) installs `takt.exe` and `takt-worker.exe` for the current user, without administrator rights, in `%LOCALAPPDATA%\takt\bin`, where the install line puts them too, and adds that folder to the user's `PATH`. An update replaces them; uninstalling removes them and the `PATH` entry, never Takt's state or cache. [`packaging/windows/msi.ps1`](packaging/windows/msi.ps1) builds it for native-packages' `msi` targets.

## macOS notarization

`takt` is a command-line program, not an app, so it ships in its archive rather than a DMG: the `macos` job hands each Mac build's directory to `native-packages notarize-macos`, which signs a copy with the Developer ID and submits it to Apple through a ZIP, then archives the signed directory. A bare executable can't carry a stapled ticket; Gatekeeper looks the ticket up online. Configure these repository secrets:

- `APPLE_CERTIFICATE_P12`: base64 PKCS#12 Developer ID Application certificate and private key.
- `APPLE_CERTIFICATE_PASSWORD`: its export password.
- `APPLE_SIGNING_IDENTITY`: the exact `Developer ID Application: Name (TEAMID)` identity.
- `APPLE_ID`, `APPLE_TEAM_ID`, `APPLE_APP_PASSWORD`: the Apple account's email, Team ID and an app-specific password.

A complete set signs and notarizes; none ships the builds unsigned; an incomplete set fails.

## One-time setup

- The GitHub repository `crmne/takt`, with a `windows-signing` environment limited to `v*` tags and the six variables above.
- An Entra app trusting `crmne/takt`'s `windows-signing` environment, with the Signer role on the signing account: add it to `crmne/terraform` (`azure/signing.tf`) as Spotifast's is.
- The Apple secrets above on the repository.
- For the recipes: `AUR_SSH_KEY`, `AUR_KNOWN_HOSTS` and `HOMEBREW_TAP_SSH_KEY` secrets (`packaging.yml`).
- For the package repositories: the `NATIVE_PACKAGES_GPG_KEY`, `AWS_ACCESS_KEY_ID` and `AWS_SECRET_ACCESS_KEY` secrets, then the variable `PUBLISH_HOSTED` set to `true`.
- For the release key: its public half in `internal/selfupdate/update-public-key.hex` and the secret `TAKT_UPDATE_SIGNING_KEY`.
