#!/usr/bin/env bash
# verify-release.sh checks a customdomain release: the signature on the checksum file (keyless cosign, tied to this
# repository's release workflow) and the checksum of the archive for this machine. It needs curl, cosign and
# sha256sum or shasum. Usage: ./verify-release.sh <version> [archive-name]   (version like 0.2.0 or v0.2.0)
set -euo pipefail

version="${1:?usage: verify-release.sh <version> [archive-name]}"
version="${version#v}"
repo="CUSTOM-DOMAIN-APP/customdomain-cli"
base="https://github.com/$repo/releases/download/v$version"

if [ -n "${2:-}" ]; then
  archive="$2"
else
  case "$(uname -s)" in
    Darwin) os=darwin ;;
    Linux) os=linux ;;
    *) echo "pass the archive name for this system as the second argument" >&2; exit 2 ;;
  esac
  case "$(uname -m)" in
    x86_64 | amd64) arch=amd64 ;;
    arm64 | aarch64) arch=arm64 ;;
    *) echo "pass the archive name for this system as the second argument" >&2; exit 2 ;;
  esac
  archive="customdomain_${version}_${os}_${arch}.tar.gz"
fi

command -v cosign >/dev/null || { echo "cosign is required: https://docs.sigstore.dev/cosign/installation/" >&2; exit 2; }
if command -v sha256sum >/dev/null; then sum=(sha256sum); else sum=(shasum -a 256); fi

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
cd "$work"

for f in checksums.txt checksums.txt.sig checksums.txt.pem "$archive"; do
  curl -fsSL -o "$f" "$base/$f"
done

cosign verify-blob \
  --certificate checksums.txt.pem \
  --signature checksums.txt.sig \
  --certificate-identity "https://github.com/$repo/.github/workflows/release.yml@refs/tags/v$version" \
  --certificate-oidc-issuer "https://token.actions.githubusercontent.com" \
  checksums.txt

# The name must match whole: the list also holds "$archive.sbom.json", which is not downloaded.
awk -v name="$archive" '$2 == name { print; found = 1 } END { exit !found }' checksums.txt >expected.txt || { echo "$archive is not in checksums.txt" >&2; exit 1; }
"${sum[@]}" -c expected.txt
echo "verified: customdomain v$version, $archive"
