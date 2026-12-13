#!/usr/bin/env bash
# Affiche les -X à passer à go build pour graver la version dans le binaire.
# Trois champs : commit court, date du commit, clean ou dirty.
# Sans dépôt git, les trois valent unknown.

set -euo pipefail

commit=$(git rev-parse --short=12 HEAD 2>/dev/null || true)
date=$(git log -1 --format=%cs 2>/dev/null || true)
tree=unknown
if [[ -z "$commit" ]]; then
	commit=unknown
	date=unknown
else
	if [[ -z "$date" ]]; then
		date=unknown
	fi
	if [[ -n "$(git status --porcelain 2>/dev/null || true)" ]]; then
		tree=dirty
	else
		tree=clean
	fi
fi

printf -- '-X f2f/internal/version.commit=%s -X f2f/internal/version.builtDate=%s -X f2f/internal/version.tree=%s\n' \
	"$commit" "$date" "$tree"
