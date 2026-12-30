#!/usr/bin/env bash
# Installs Takt's Homebrew formula from archives built here, starts a fleet
# with it and upgrades it, on a throwaway Mac: CI's (packaging.yml). It
# checks the app bundle Homebrew links, and that a coordinator installed
# this way serves other Macs a program that verifies alone.
#   script/trial-homebrew.sh DIR    (DIR holds release-build's directories
#                                    for the versions 0.0.1 and 0.0.2)
set -euo pipefail
[[ ${GITHUB_ACTIONS:-} == true ]] || { echo "This installs and starts Takt: it runs in CI only" >&2; exit 2; }
cd "$(dirname "$0")/.."
dir=$(cd "$1" && pwd)
arch=arm64
[[ $(uname -m) == arm64 ]] || arch=amd64
export HOMEBREW_NO_AUTO_UPDATE=1 HOMEBREW_NO_ENV_HINTS=1 HOMEBREW_NO_INSTALL_CLEANUP=1

brew tap-new --no-git takt/trial >/dev/null
formulas=$(brew --repository takt/trial)/Formula
formula() {
  local archive=$dir/takt_$1_darwin_$arch sum
  # Signed as a release is, but ad hoc: the bare program, then the bundle.
  codesign --force -s - "$archive/takt"
  codesign --force -s - "$archive/takt.app"
  script/release-archive "$archive"
  sum=$(shasum -a 256 "$archive.tar.gz" | cut -d' ' -f1)
  sed -e "s#@VERSION@#$1#" -e "s#@[A-Z0-9_]*_URL@#file://$archive.tar.gz#" \
    -e "s#@[A-Z0-9_]*_SHA256@#$sum#" packaging/homebrew/takt.rb.in >"$formulas/takt.rb"
}
bundle() { # macOS files its privacy choices under this identifier
  local keg
  keg=$(brew --prefix)/opt/takt/libexec
  [[ $(realpath "$(brew --prefix)/bin/takt") == */Cellar/takt/$1/libexec/takt.app/Contents/MacOS/takt ]]
  codesign --verify --strict "$keg/takt.app"
  codesign --verify --strict "$keg/takt"
  codesign -dv "$keg/takt.app" 2>&1 | grep -qx 'Identifier=now.takt.takt'
  takt version | grep -F "$1"
}
answers() { for _ in {1..60}; do takt status >/dev/null 2>&1 && return; sleep 1; done; takt status; }

echo "== install"
formula 0.0.1
brew install takt/trial/takt
bundle 0.0.1
brew test takt/trial/takt

echo "== a fleet of its own"
takt install-wizard --coordinator --yes
answers
grep -h "bin/takt</string>" ~/Library/LaunchAgents/now.takt.*.plist | sort -u
! grep -l "Cellar" ~/Library/LaunchAgents/now.takt.*.plist

echo "== the program it gives other Macs"
curl -fsSk --retry 5 --retry-connrefused -o served "https://127.0.0.1:7743/bin/takt-darwin-$arch"
codesign --verify --strict served
cmp served "$(brew --prefix)/opt/takt/libexec/takt"

echo "== upgrade"
formula 0.0.2
brew upgrade takt/trial/takt
bundle 0.0.2
answers
