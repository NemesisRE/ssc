#!/bin/sh
# Prints the licenses of everything that is part of the binaries of a release. Most of
# them ask for their text to come with each copy.
set -eu

entry() { # name, folder
	printf '%s\n%s\n\n' "================================================================" "$1"
	found=
	for file in "$2"/LICENSE* "$2"/COPYING* "$2"/NOTICE*; do
		[ -f "$file" ] || continue
		cat "$file"
		echo
		case $file in */NOTICE*) ;; *) found=yes ;; esac
	done
	if [ -z "$found" ]; then
		echo "$1 has no license file" >&2
		exit 1
	fi
}

echo "ssc contains the Go standard library and the following modules."
echo
entry "Go $(go env GOVERSION)" "$(go env GOROOT)"

modules=$(
	for os in linux darwin windows; do
		GOOS=$os go list -deps -f '{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}} {{.Dir}}{{end}}{{end}}' ./cmd/ssc
	done
)
echo "$modules" | sort -u | while read -r name version dir; do
	entry "$name $version" "$dir"
done
