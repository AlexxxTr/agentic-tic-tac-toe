#!/usr/bin/env bash
# Update a vendored JS file in internal/server/static from its npm release.
#
#   scripts/vendor-js.sh <npm-package> <version|latest> <file-in-package> <name>
#
# Downloads the package tarball, checks its sha512 against the integrity value
# published in the npm registry, and installs <file-in-package> as
# static/<name>-<version>.min.js, replacing the old version and updating every
# reference to the old file name. Commit the result.
set -euo pipefail

[ $# -eq 4 ] || { echo "usage: $0 <npm-package> <version|latest> <file-in-package> <name>" >&2; exit 2; }
pkg=$1 want=$2 file=$3 name=$4

root=$(git rev-parse --show-toplevel)
static=$root/internal/server/static

version=$(npm view "$pkg@$want" version | tail -n1 | sed "s/.* '\(.*\)'$/\1/")
[ -n "$version" ] || { echo "no version $want of $pkg" >&2; exit 1; }
integrity=$(npm view "$pkg@$version" dist.integrity)
case $integrity in sha512-*) ;; *) echo "unexpected integrity for $pkg@$version: $integrity" >&2; exit 1 ;; esac

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
tarball=$(npm pack "$pkg@$version" --pack-destination "$tmp" --silent)

got=sha512-$(openssl dgst -sha512 -binary "$tmp/$tarball" | base64 -w0)
[ "$got" = "$integrity" ] || { echo "checksum mismatch for $pkg@$version" >&2; exit 1; }

new=$name-$version.min.js
mapfile -t olds < <(cd "$static" && ls "$name"-[0-9]*.min.js 2>/dev/null || true)
tar -xzOf "$tmp/$tarball" "package/$file" > "$tmp/$new"
mv "$tmp/$new" "$static/$new"

for old in "${olds[@]}"; do
	[ "$old" = "$new" ] && continue
	rm "$static/$old"
	grep -rlF --exclude-dir=node_modules --exclude-dir=.git "$old" "$root" |
		xargs -r sed -i "s/${old//./\\.}/$new/g"
	echo "replaced $old"
done
echo "$pkg@$version -> internal/server/static/$new (checksum ok)"
