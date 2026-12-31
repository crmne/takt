#!/bin/sh
# Install Takt for the whole machine, then join a fleet or start one.
#
#   curl -fsSL https://takt.now/install | sh
#   curl -fsSL https://takt.now/install | sh -s -- --dry-run   # print the commands, run none
#
# Linux: adds the signed "plenty" package repository at pkgs.plenty.is to
# apt (Debian, Ubuntu and their derivatives), dnf (Fedora, RHEL and its
# rebuilds) or pacman (Arch, Manjaro, Omarchy), and installs the takt
# package, which brings Docker and git. Updates then come with the
# system's. NixOS gets the lines for its configuration (Takt's flake and
# module), and nothing is installed. Other distributions get a refusal that
# points at the manual steps (https://takt.now/installing/#other-linux) and
# the release archive.
#
# macOS: brew install crmne/tap/takt where Homebrew is, else the release
# archive, checked against the release's checksums, in /usr/local/bin.
#
# Windows: install.ps1 (irm https://takt.now/install.ps1 | iex) or the MSI.
#
# Then takt install-wizard joins a fleet it finds on the network or starts
# a new one, on the terminal. With no terminal (an agent, a script), say
# what to do: --join <code>, --fleet <name>, --coordinator, --yes.
#
# Options, passed after sh -s --:
#   --join <code>        join with a code from takt join-command
#   --fleet <name>       join the fleet found here with that name
#   --coordinator        start a new fleet here
#   --separate           with --coordinator: don't ask, though the network has a fleet
#   --yes                take the defaults
#   --name <name>        this machine's name in the fleet
#   --jobs, --interactive, --auto-sleep on|off   this machine's settings
#   --no-agents          don't teach this machine's coding agents
#   --whole-machine      a Mac: run from boot, for Linux container jobs only
#   --no-wizard          install, and leave the fleet for later
#   --beta               Linux: also add the beta repository ("plenty-beta"),
#                        which has the pre-releases, and install its newest
#   --dry-run            print the commands it would run, and run none
#
# For the lab and tests: TAKT_FROM_DIR (a folder with the release archive)
# or TAKT_RELEASE_URL install the archive into /usr/local/bin (or
# TAKT_INSTALL_DIR), on Linux too, with no package and so no updates;
# TAKT_VERSION picks its version; TAKT_PKGS_URL is another package
# repository, signed by the same key; TAKT_OS_RELEASE reads another
# os-release file. A coordinator's join line runs this script with
# TAKT_NO_NEXT=1, as it joins the machine itself.
#
# Everything runs from main, called on the last line: a download cut short
# defines nothing it runs, and any step that fails stops the installer with
# a non-zero exit.
set -eu

# The package repository, shared by Plenty's apps: one prefix for each
# package manager under it, and the fingerprint of the key that signs it.
PKGS_URL="${TAKT_PKGS_URL:-https://pkgs.plenty.is}"
APT_PREFIX=apt
RPM_PREFIX=rpm
ARCH_PREFIX=arch
REPO_NAME=plenty
KEY_FINGERPRINT=B0B95BF2B3E883399AD408210F7B5D50F63E25E8

VERSION="${TAKT_VERSION:-0.5.0}"
RELEASES=https://github.com/crmne/takt/releases
MANUAL=https://takt.now/installing/#other-linux
NIX_GUIDE=https://takt.now/installing/#nix

# sq quotes a value for the shell, for the wizard's command line.
sq() { printf "'%s'" "$(printf %s "$1" | sed "s/'/'\\\\''/g")"; }

# paint wraps text in an SGR colour when stdout is a terminal and NO_COLOR
# isn't set.
paint() {
  if [ -n "$COLOR" ]; then printf '\033[%sm%s\033[0m' "$1" "$2"; else printf %s "$2"; fi
}
say() { printf '%s\n' "$*"; }
ok() { say "$(paint 32 ✓) $*"; }
die() {
  say "$(paint 31 "takt install: $1")" >&2
  shift
  for line in "$@"; do say "$line" >&2; done
  exit 1
}
# show prints a command it runs, dim, as + command.
show() { say "$(paint 2 "+ $*")"; }

# run prints a command, then runs it unless this is a dry run.
run() {
  show "$*"
  [ -n "$DRY_RUN" ] || "$@"
}

# quiet is run for chatty commands (package managers): their output shows
# only when they fail. sudo still asks for a password on the terminal.
quiet() {
  show "$*"
  [ -z "$DRY_RUN" ] || return 0
  if ! "$@" >"$WORK/log" 2>&1; then
    cat "$WORK/log" >&2
    die "this step failed: $*" "Its output is above. Nothing after it ran; run the installer again once it's fixed."
  fi
}

# put_file writes standard input to a root-owned file; a dry run prints it.
put_file() {
  if [ -n "$DRY_RUN" ]; then
    show "write $1:"
    sed 's/^/    /' | while IFS= read -r line; do say "$(paint 2 "$line")"; done
    return 0
  fi
  cat >"$WORK/file"
  run $SUDO install -m 0644 "$WORK/file" "$1"
}

# fetch downloads a URL to a file.
fetch() { curl -fsSL "$1" -o "$2"; }

# check_key refuses a key whose primary key isn't the pinned one, or that
# holds more than one key, before anything trusts it.
check_key() {
  [ -n "$DRY_RUN" ] && { show "check that the key's fingerprint is $KEY_FINGERPRINT"; return 0; }
  command -v gpg >/dev/null 2>&1 || die "gpg is needed to check the repository's signing key, and isn't installed."
  mkdir -p -m 700 "$WORK/gnupg"
  fprs=$(gpg --homedir "$WORK/gnupg" --batch --show-keys --with-colons "$1" 2>/dev/null |
    sed -n '/^pub:/{n;s/^fpr:\{9\}\([^:]*\):.*/\1/p;}')
  if [ "$fprs" != "$KEY_FINGERPRINT" ]; then
    die "the signing key at $2 isn't the one Takt expects." \
      "Expected $KEY_FINGERPRINT, got ${fprs:-no key}. Nothing was trusted or installed." \
      "Report it at https://github.com/crmne/takt/issues."
  fi
}

# get_key downloads the repository's key from url, checks it, and leaves
# it at $WORK/key.
get_key() {
  show "curl -fsSL $1 -o $WORK/key"
  if [ -z "$DRY_RUN" ] && ! fetch "$1" "$WORK/key"; then
    die "couldn't download the signing key from $1." "Nothing was installed. Try again in a moment."
  fi
  check_key "$WORK/key" "$1"
}

# The beta channel: a repository of its own in the stable one's beta/
# folder, named plenty-beta and signed by the same key. It has every
# pre-release and every stable release, so a machine that reads it is
# offered the newest of both.
beta_note() {
  [ -n "$DRY_RUN" ] || ok "Added the beta repository, $PKGS_URL/$1/beta: this machine is offered pre-releases too"
}

# added says the repository is in, and whose key signs it.
added() {
  [ -n "$DRY_RUN" ] || ok "Added $PKGS_URL, its signing key checked ($(printf %s "$KEY_FINGERPRINT" | cut -c1-4)...$(printf %s "$KEY_FINGERPRINT" | cut -c37-40))"
}

# os_release reads /etc/os-release (or TAKT_OS_RELEASE) into ID, ID_LIKE
# and PRETTY_NAME, without running it.
os_release() {
  file="${TAKT_OS_RELEASE:-/etc/os-release}"
  [ -f "$file" ] || file=/usr/lib/os-release
  ID="" ID_LIKE="" PRETTY_NAME=""
  [ -f "$file" ] || return 0
  ID=$(sed -n 's/^ID=//p' "$file" | tr -d '"' | head -n 1)
  ID_LIKE=$(sed -n 's/^ID_LIKE=//p' "$file" | tr -d '"' | head -n 1)
  PRETTY_NAME=$(sed -n 's/^PRETTY_NAME=//p' "$file" | tr -d '"' | head -n 1)
}

# package_manager picks apt, dnf or pacman from the distribution, and the
# package manager it has; "" for any other.
package_manager() {
  ids=" $ID $ID_LIKE "
  case "$ids" in
    *" steamos "*) return 0 ;; # its system files are read-only and each update replaces them
  esac
  case "$ids" in
    *" debian "* | *" ubuntu "*) echo apt ;;
    *" fedora "* | *" rhel "* | *" centos "* | *" rocky "* | *" almalinux "* | *" ol "* | *" amzn "*) echo dnf ;;
    *" arch "*) echo pacman ;;
    *" suse "* | *" opensuse "* | *" opensuse-"*) echo zypper ;;
  esac
  return 0
}

refuse_linux() {
  die "Takt has no package for ${PRETTY_NAME:-${ID:-this Linux}} yet, so nothing was installed." \
    "Its packages are for Debian, Ubuntu, Fedora, RHEL, openSUSE and Arch Linux, and the distributions built on them (apt, dnf, zypper and pacman)." \
    "" \
    "To install it by hand, follow $MANUAL" \
    "If you know your way around, the release archive is at $RELEASES/latest"
}

install_apt() {
  if ! command -v gpg >/dev/null 2>&1; then
    quiet $SUDO apt-get update
    quiet $SUDO env DEBIAN_FRONTEND=noninteractive apt-get install -y gpg
  fi
  keyring=/etc/apt/keyrings/$REPO_NAME.gpg
  get_key "$PKGS_URL/$APT_PREFIX/$REPO_NAME.gpg"
  run $SUDO install -d -m 0755 /etc/apt/keyrings
  run $SUDO install -m 0644 "$WORK/key" "$keyring"
  put_file /etc/apt/sources.list.d/$REPO_NAME.sources <<EOF
Types: deb
URIs: $PKGS_URL/$APT_PREFIX
Suites: stable
Components: main
Signed-By: $keyring
EOF
  added
  if [ -n "$BETA" ]; then
    put_file /etc/apt/sources.list.d/$REPO_NAME-beta.sources <<EOF
Types: deb
URIs: $PKGS_URL/$APT_PREFIX/beta
Suites: beta
Components: main
Signed-By: $keyring
EOF
    beta_note "$APT_PREFIX"
  fi
  quiet $SUDO apt-get update
  quiet $SUDO env DEBIAN_FRONTEND=noninteractive apt-get install -y takt
}

install_dnf() {
  repo_url="$PKGS_URL/$RPM_PREFIX/$REPO_NAME.repo"
  key_file=/etc/pki/rpm-gpg/RPM-GPG-KEY-$REPO_NAME
  show "curl -fsSL $repo_url -o $WORK/$REPO_NAME.repo"
  if [ -z "$DRY_RUN" ]; then
    fetch "$repo_url" "$WORK/$REPO_NAME.repo" || die "couldn't download $repo_url." "Nothing was installed. Try again in a moment."
    grep -q '^repo_gpgcheck *= *1' "$WORK/$REPO_NAME.repo" ||
      die "$repo_url doesn't check the repository's signature (repo_gpgcheck=1), so Takt won't add it. Nothing was installed." \
        "Report it at https://github.com/crmne/takt/issues."
  fi
  # dnf trusts only the key checked here, from a local file, never one it
  # downloads itself.
  get_key "$PKGS_URL/$RPM_PREFIX/$REPO_NAME.asc"
  run $SUDO install -d -m 0755 /etc/pki/rpm-gpg
  run $SUDO install -m 0644 "$WORK/key" "$key_file"
  show "point $REPO_NAME.repo's gpgkey at file://$key_file"
  [ -n "$DRY_RUN" ] || sed -i.bak "s|^gpgkey *=.*|gpgkey=file://$key_file|" "$WORK/$REPO_NAME.repo"
  run $SUDO install -m 0644 "$WORK/$REPO_NAME.repo" /etc/yum.repos.d/$REPO_NAME.repo
  added
  if [ -n "$BETA" ]; then
    beta_url="$PKGS_URL/$RPM_PREFIX/beta/$REPO_NAME-beta.repo"
    show "curl -fsSL $beta_url -o $WORK/$REPO_NAME-beta.repo"
    if [ -z "$DRY_RUN" ]; then
      fetch "$beta_url" "$WORK/$REPO_NAME-beta.repo" || die "couldn't download $beta_url." "Takt's stable repository was added, and nothing was installed. Try again in a moment."
      grep -q '^repo_gpgcheck *= *1' "$WORK/$REPO_NAME-beta.repo" ||
        die "$beta_url doesn't check the repository's signature (repo_gpgcheck=1), so Takt won't add it. Nothing was installed." \
          "Report it at https://github.com/crmne/takt/issues."
      sed -i.bak "s|^gpgkey *=.*|gpgkey=file://$key_file|" "$WORK/$REPO_NAME-beta.repo"
    fi
    run $SUDO install -m 0644 "$WORK/$REPO_NAME-beta.repo" /etc/yum.repos.d/$REPO_NAME-beta.repo
    beta_note "$RPM_PREFIX"
  fi
  # dnf install leaves an installed takt at its version, so running the
  # installer again to update it takes an upgrade too. The repositories'
  # lists are read again once, for both.
  quiet $SUDO dnf install -y --refresh takt
  quiet $SUDO dnf upgrade -y takt
}

# install_zypper reads the same repository as dnf. rpm trusts the key
# checked here; zypper checks the repository's signed metadata, which
# carries every package's checksum, and each package's own signature where
# it has one.
install_zypper() {
  get_key "$PKGS_URL/$RPM_PREFIX/$REPO_NAME.asc"
  run $SUDO rpm --import "$WORK/key"
  if [ -n "$DRY_RUN" ] || ! zypper --non-interactive repos "$REPO_NAME" >/dev/null 2>&1; then
    quiet $SUDO zypper --non-interactive addrepo --refresh --gpgcheck-allow-unsigned-package "$PKGS_URL/$RPM_PREFIX" "$REPO_NAME"
  fi
  added
  if [ -n "$BETA" ]; then
    if [ -n "$DRY_RUN" ] || ! zypper --non-interactive repos "$REPO_NAME-beta" >/dev/null 2>&1; then
      quiet $SUDO zypper --non-interactive addrepo --refresh --gpgcheck-allow-unsigned-package "$PKGS_URL/$RPM_PREFIX/beta" "$REPO_NAME-beta"
    fi
    beta_note "$RPM_PREFIX"
  fi
  quiet $SUDO zypper --non-interactive install takt
  [ -z "$BETA" ] || quiet $SUDO zypper --non-interactive update takt
}

# on_omarchy says whether this Arch is Omarchy, which wants every system
# upgrade to go through omarchy update and refuses pacman -Syu.
on_omarchy() {
  [ -e /usr/bin/omarchy-update-pacman-guard ] && return 0
  pacman -Qq omarchy omarchy-dev 2>/dev/null | grep -q .
}

install_pacman() {
  get_key "$PKGS_URL/$ARCH_PREFIX/$REPO_NAME.asc"
  quiet $SUDO pacman-key --init
  quiet $SUDO pacman-key --add "$WORK/key"
  quiet $SUDO pacman-key --lsign-key "$KEY_FINGERPRINT"
  if ! grep -qxF "[$REPO_NAME]" /etc/pacman.conf 2>/dev/null; then
    show "append to /etc/pacman.conf:"
    section=$(printf '\n[%s]\nSigLevel = Required\nServer = %s/%s/$arch\n' "$REPO_NAME" "$PKGS_URL" "$ARCH_PREFIX")
    printf '%s\n' "$section" | sed '1d; s/^/    /' | while IFS= read -r line; do say "$(paint 2 "$line")"; done
    [ -n "$DRY_RUN" ] || printf '%s\n' "$section" | $SUDO tee -a /etc/pacman.conf >/dev/null
  fi
  added
  if [ -n "$BETA" ]; then
    # Above the stable section: pacman takes a package from the first
    # repository that lists it.
    beta_section=$(printf '[%s-beta]\nSigLevel = Required\nServer = %s/%s/beta/$arch\n' "$REPO_NAME" "$PKGS_URL" "$ARCH_PREFIX")
    if ! grep -qxF "[$REPO_NAME-beta]" /etc/pacman.conf 2>/dev/null; then
      show "add to /etc/pacman.conf, above [$REPO_NAME]:"
      printf '%s\n' "$beta_section" | sed 's/^/    /' | while IFS= read -r line; do say "$(paint 2 "$line")"; done
      if [ -z "$DRY_RUN" ]; then
        SECTION=$beta_section awk -v stable="[$REPO_NAME]" '
          $0 == stable && !done { print ENVIRON["SECTION"]; print ""; done = 1 }
          { print }
          END { if (!done) { print ""; print ENVIRON["SECTION"] } }' /etc/pacman.conf >"$WORK/pacman.conf"
        $SUDO cp "$WORK/pacman.conf" /etc/pacman.conf
      fi
    fi
    beta_note "$ARCH_PREFIX"
  fi
  if on_omarchy; then
    # Only the repository's own list is refreshed: omarchy update upgrades
    # the rest, and keeps Takt up to date from now on.
    only="$WORK/pacman-$REPO_NAME.conf"
    [ -n "$DRY_RUN" ] || {
      pacman-conf | awk '/^\[/ { keep = ($0 == "[options]") } keep' >"$only"
      [ -z "$BETA" ] || printf '%s\n' "$beta_section" >>"$only"
      printf '[%s]\nSigLevel = Required\nServer = %s/%s/$arch\n' "$REPO_NAME" "$PKGS_URL" "$ARCH_PREFIX" >>"$only"
    }
    quiet $SUDO pacman -Sy --config "$only"
    quiet $SUDO pacman -S --needed --noconfirm takt
  else
    # Arch installs a package with the rest of the system up to date.
    quiet $SUDO pacman -Syu --needed --noconfirm takt
  fi
}

# start_docker starts Docker, which the package brings, where systemd runs
# and nothing started it (Fedora and Arch don't).
start_docker() {
  [ -d /run/systemd/system ] || return 0
  systemctl is-active --quiet docker 2>/dev/null && return 0
  quiet $SUDO systemctl enable --now docker
}

# install_linux installs the takt package.
# refuse_nixos: a NixOS machine is what its configuration says, so a script
# installs nothing there. It names the lines that do.
refuse_nixos() {
  die "${PRETTY_NAME:-NixOS} installs software from its configuration, so nothing was installed." \
    "Add Takt's flake to your configuration's inputs, and its module to this machine:" \
    "" \
    '  inputs.takt.url = "github:crmne/takt";' \
    "" \
    "  imports = [ inputs.takt.nixosModules.takt ];" \
    "  services.takt = {" \
    "    enable = true;" \
    '    settings.users = [ "your-login" ];' \
    "    coordinator.enable = true; # on the machine that places the jobs" \
    "    worker.enable = true;      # on each machine that runs them" \
    "  };" \
    "" \
    "Then run sudo nixos-rebuild switch. To try the CLI alone: nix run github:crmne/takt" \
    "The guide, with joining a fleet: $NIX_GUIDE"
}

install_linux() {
  os_release
  [ "$ID" != nixos ] || refuse_nixos
  if [ -e /run/ostree-booted ]; then
    die "${PRETTY_NAME:-This system} is image-based: its /usr is read-only, so no package can be installed. Nothing was installed." \
      "To install Takt by hand, follow $MANUAL"
  fi
  PM=$(package_manager)
  [ -n "$PM" ] || refuse_linux
  tool=$PM
  [ "$PM" = apt ] && tool=apt-get
  command -v "$tool" >/dev/null 2>&1 ||
    die "Takt installs with $tool on ${PRETTY_NAME:-$ID}, and $tool isn't here, so nothing was installed." \
      "To install it by hand, follow $MANUAL"
  need_root
  was /usr/bin/takt
  say "Installing Takt on ${PRETTY_NAME:-$ID}, with $PM"
  case "$PM" in
    apt) install_apt ;;
    dnf) install_dnf ;;
    pacman) install_pacman ;;
    zypper) install_zypper ;;
  esac
  start_docker
  BIN=/usr/bin/takt
  [ -n "$DRY_RUN" ] || ok "Takt $("$BIN" version 2>/dev/null) installed, with Docker and git; it updates with the rest of the system"
}

# verify refuses an archive whose SHA-256 isn't the one its checksums file
# names for it.
verify() {
  expected=$(awk -v f="$ARCHIVE" '$2 == f || $2 == "*" f {print $1; exit}' "$2")
  [ -n "$expected" ] || die "the release's checksums.txt has no line for $ARCHIVE, so it can't be verified; nothing was installed."
  if command -v sha256sum >/dev/null 2>&1; then
    actual=$(sha256sum "$1" | awk '{print $1}')
  else
    actual=$(shasum -a 256 "$1" | awk '{print $1}')
  fi
  [ "$actual" = "$expected" ] || die "$ARCHIVE doesn't match the release's checksum (expected $expected, got $actual); nothing was installed." \
    "Download it again, and report it at https://github.com/crmne/takt/issues if it keeps happening."
}

# install_archive puts the release archive's takt in /usr/local/bin: on a
# Mac without Homebrew, and in the lab (TAKT_FROM_DIR, TAKT_RELEASE_URL).
install_archive() {
  ARCHIVE="takt_${VERSION}_${OS}_${ARCH}.tar.gz"
  mkdir -p "$WORK/x"
  if [ -n "${TAKT_FROM_DIR:-}" ]; then
    if [ -f "$TAKT_FROM_DIR/$ARCHIVE" ]; then
      [ -f "$TAKT_FROM_DIR/checksums.txt" ] && verify "$TAKT_FROM_DIR/$ARCHIVE" "$TAKT_FROM_DIR/checksums.txt"
      tar -xzf "$TAKT_FROM_DIR/$ARCHIVE" -C "$WORK/x"
    elif [ -f "$TAKT_FROM_DIR/takt-$OS-$ARCH" ]; then
      cp "$TAKT_FROM_DIR/takt-$OS-$ARCH" "$WORK/x/takt"
    else
      die "neither $ARCHIVE nor takt-$OS-$ARCH is in $TAKT_FROM_DIR"
    fi
  else
    base="${TAKT_RELEASE_URL:-$RELEASES/download/v$VERSION}"
    show "curl -fsSL $base/$ARCHIVE"
    if [ -z "$DRY_RUN" ]; then
      if ! code=$(curl -fsSL -w '%{http_code}' "$base/$ARCHIVE" -o "$WORK/$ARCHIVE"); then
        if [ "$code" = 404 ] && [ -n "${TAKT_VERSION:-}" ]; then
          die "takt $VERSION isn't published for $OS/$ARCH ($base/$ARCHIVE isn't there); nothing was installed. Leave out TAKT_VERSION to install the current version."
        elif [ "$code" = 404 ]; then
          die "takt $VERSION isn't published for $OS/$ARCH ($base/$ARCHIVE isn't there); nothing was installed. Report it at https://github.com/crmne/takt/issues."
        fi
        die "couldn't download $base/$ARCHIVE; nothing was installed. Try again in a moment."
      fi
      curl -fsSL "$base/checksums.txt" -o "$WORK/checksums.txt" ||
        die "couldn't download $base/checksums.txt, so $ARCHIVE can't be verified; nothing was installed. Try again in a moment."
      verify "$WORK/$ARCHIVE" "$WORK/checksums.txt"
      tar -xzf "$WORK/$ARCHIVE" -C "$WORK/x"
    fi
  fi
  BIN="$INSTALL_DIR/takt"
  was "$BIN"
  if [ -L "$BIN" ] && [ -n "$FROM" ]; then
    # Takt set up for the whole machine links its program here to its own
    # copy, which the wizard's update replaces from this one, restarting
    # its services: the link stays.
    BIN="$WORK/takt" STAGED=1
    run install -m 0755 "$WORK/x/takt" "$BIN"
    return
  fi
  # sudo only where the folder isn't this person's to write (Homebrew's
  # /usr/local/bin on an Intel Mac is).
  as_root=$SUDO
  if [ -z "$DRY_RUN" ] && [ ! -e "$INSTALL_DIR" ]; then mkdir -p "$INSTALL_DIR" 2>/dev/null || true; fi
  if [ -w "$INSTALL_DIR" ]; then
    as_root=""
  else
    need_root
    [ -d "$INSTALL_DIR" ] || run $SUDO install -d -m 0755 "$INSTALL_DIR"
  fi
  run $as_root install -m 0755 "$WORK/x/takt" "$BIN"
  if [ -z "$DRY_RUN" ]; then
    if [ "$OS" = darwin ]; then
      ok "Takt $VERSION installed in $INSTALL_DIR"
    else
      ok "Takt $VERSION installed in $INSTALL_DIR from the release archive"
    fi
  fi
}

# was reads the version of the takt at $1 before it is replaced, for the
# wizard to say what it updated from.
was() {
  if [ -x "$1" ]; then FROM=$("$1" version 2>/dev/null || true); fi
}

# need_root stops the installer where it needs root and can't get it.
need_root() {
  [ -n "$SUDO" ] || [ "$(id -u)" = 0 ] || [ -n "$DRY_RUN" ] ||
    die "installing Takt needs root: run the installer as root, or install sudo."
}

# find_brew puts Homebrew on PATH where it is installed but the shell
# doesn't know it, as over ssh, which skips the login profile.
find_brew() {
  command -v brew >/dev/null 2>&1 && return 0
  for b in /opt/homebrew/bin/brew /usr/local/bin/brew; do
    if [ -x "$b" ]; then
      PATH="$(dirname "$b"):$PATH"
      export PATH
      return 0
    fi
  done
  return 1
}

install_darwin() {
  # A Takt installed from the release archive (a plain file in the
  # archive's folder, where Homebrew's would be a link) stays so: Homebrew
  # beside it would leave two.
  if [ -z "${TAKT_FROM_DIR:-}${TAKT_RELEASE_URL:-}" ] && ! { [ -f "$INSTALL_DIR/takt" ] && [ ! -L "$INSTALL_DIR/takt" ]; } && find_brew; then
    say "Installing Takt on macOS, with Homebrew"
    BIN="$(brew --prefix)/bin/takt"
    was "$BIN"
    quiet brew install crmne/tap/takt
    [ -n "$DRY_RUN" ] || ok "Takt $("$BIN" version 2>/dev/null || echo "") installed with Homebrew"
    return 0
  fi
  say "Installing Takt on macOS, from its release archive"
  install_archive
}

main() {
WIZARD_ARGS=""
NO_WIZARD=${TAKT_NO_WIZARD:-}
DRY_RUN=""
ANSWERED=""
FROM=""
STAGED=""
BETA=""
while [ $# -gt 0 ]; do
  case "$1" in
    --join | --fleet | --name | --jobs | --auto-sleep | --interactive)
      [ $# -ge 2 ] || { echo "takt install: $1 needs a value" >&2; exit 2; }
      WIZARD_ARGS="$WIZARD_ARGS $1 $(sq "$2")"
      case $1 in --join | --fleet) ANSWERED=1 ;; esac
      shift 2 ;;
    --whole-machine)
      WIZARD_ARGS="$WIZARD_ARGS $1"; shift ;;
    --coordinator | --separate | --yes | --no-agents)
      WIZARD_ARGS="$WIZARD_ARGS $1"; ANSWERED=1; shift ;;
    --no-wizard) NO_WIZARD=1; shift ;;
    --dry-run) DRY_RUN=1; shift ;;
    --beta) BETA=1; shift ;;
    coordinator) WIZARD_ARGS="$WIZARD_ARGS --coordinator"; ANSWERED=1; shift ;; # an older spelling
    --user) echo "takt install: this installer does not accept --user. For per-user setup, download the binary and run takt setup --user" >&2; exit 2 ;;
    *) echo "takt install: unknown argument $1 (--join <code>, --fleet <name>, --coordinator, --separate, --yes, --name <name>, --no-agents, --no-wizard, --beta, --dry-run)" >&2; exit 2 ;;
  esac
done
[ -n "${TAKT_JOIN:-}${TAKT_FLEET:-}${TAKT_COORDINATOR:-}${TAKT_YES:-}" ] && ANSWERED=1
COLOR=""
[ -t 1 ] && [ -z "${NO_COLOR:-}" ] && [ "${TERM:-}" != dumb ] && COLOR=1

case "$(uname -s)" in
  Linux) OS=linux ;;
  Darwin) OS=darwin ;;
  MINGW* | MSYS* | CYGWIN*)
    say "On Windows, install Takt from PowerShell:"
    say ""
    say "  irm https://takt.now/install.ps1 | iex"
    say ""
    say "or with the Windows Installer package (.msi) from $RELEASES/latest"
    exit 1 ;;
  *) die "Takt runs on Linux, macOS and Windows, not $(uname -s)." ;;
esac
case "$(uname -m)" in
  x86_64 | amd64) ARCH=amd64 ;;
  arm64 | aarch64) ARCH=arm64 ;;
  *) die "Takt runs on x86_64 and arm64, not $(uname -m)." ;;
esac

SUDO=""
if [ "$(id -u)" != 0 ] && { command -v sudo >/dev/null 2>&1 || [ -n "$DRY_RUN" ]; }; then
  SUDO=sudo
fi
INSTALL_DIR="${TAKT_INSTALL_DIR:-/usr/local/bin}"
command -v curl >/dev/null 2>&1 || die "the installer needs curl, which isn't installed."
WORK=$(mktemp -d "${TMPDIR:-/tmp}/takt-install.XXXXXX")
trap 'rm -rf "$WORK"' EXIT

if [ -n "$BETA" ] && { [ "$OS" != linux ] || [ -n "${TAKT_FROM_DIR:-}${TAKT_RELEASE_URL:-}" ]; }; then
  die "--beta adds the beta package repository, which only Linux packages have. Nothing was installed." \
    "Download a pre-release for this machine from $RELEASES"
fi
if [ "$OS" = linux ] && [ -z "${TAKT_FROM_DIR:-}${TAKT_RELEASE_URL:-}" ]; then
  install_linux
elif [ "$OS" = linux ]; then
  install_archive
else
  install_darwin
fi

# The wizard: join a fleet or start one. It reads the terminal even when
# this script comes through a pipe; with no terminal (an agent, a script)
# it runs only when told what to do (--join, --coordinator, --yes).
[ -n "$FROM" ] && WIZARD_ARGS="$WIZARD_ARGS --from $(sq "$FROM")"
if [ -n "$DRY_RUN" ]; then
  [ -n "$NO_WIZARD" ] || show "takt install-wizard$WIZARD_ARGS"
  say ""
  say "Dry run: nothing changed."
  exit 0
fi
if [ -n "$STAGED" ] && [ -n "$NO_WIZARD" ]; then
  die "Takt runs for the whole machine here, and --no-wizard leaves it as it is: nothing was updated." \
    "Run the installer again without --no-wizard to update it."
fi
if [ -n "$STAGED" ]; then
  ANSWERED=1 # an update asks nothing
fi
if [ -n "$NO_WIZARD" ] || { [ -z "$ANSWERED" ] && ! (: </dev/tty) 2>/dev/null; }; then
  say ""
  [ -n "${TAKT_NO_NEXT:-}" ] || say "Next: $(paint 1 "takt install-wizard") joins a fleet or starts one."
  exit 0
fi
say ""
if [ -n "$ANSWERED" ]; then
  eval "\"\$BIN\" install-wizard $WIZARD_ARGS" </dev/null
else
  eval "\"\$BIN\" install-wizard $WIZARD_ARGS" </dev/tty
fi
}

main "$@"
