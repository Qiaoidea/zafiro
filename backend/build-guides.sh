#!/bin/sh
set -eu
out=${1:?Specify output directory}
mkdir -p "$out"
for slug in quickstart agent-guide; do
    title=$(sed -n '1s/^# //p' "$slug.md")
    pandoc --from=gfm --to=html5 --template=guide.template --syntax-highlighting=none \
        -V "pagetitle=$title" -V "slug=$slug" "$slug.md" -o "$out/$slug.html"
    cp "$slug.md" "$out/"
done
