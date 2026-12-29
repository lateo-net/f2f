#!/usr/bin/env bash
# Compile le client et le serveur pour chaque plateforme documentée,
# et range les binaires dans builds/<plateforme>/.
# Sans argument, toutes les cibles sont construites.
# Avec des arguments, seuls ces noms sont construits (exemple : linux-amd64).

set -euo pipefail

# Répertoire racine du dépôt, quel que soit l'endroit d'où le script est lancé.
root=$(cd "$(dirname "$0")/.." && pwd)
cd "$root"
out="$root/builds"

# Cibles alignées sur les workflows GitHub et ForgeJo, et sur docs/developpement/BUILD.md.
# Chaque ligne : GOOS GOARCH nom-du-dossier.
targets=(
	"linux amd64 linux-amd64"
	"linux arm64 linux-arm64"
	"windows amd64 windows-amd64"
	"freebsd amd64 freebsd-amd64"
	"freebsd arm64 freebsd-arm64"
	"darwin amd64 darwin-amd64"
	"darwin arm64 darwin-arm64"
)

# usage explique comment lancer le script.
usage() {
	echo "usage: scripts/build.sh [linux-amd64 linux-arm64 windows-amd64 freebsd-amd64 freebsd-arm64 darwin-amd64 darwin-arm64 ...]" >&2
}

# ext_for ajoute .exe aux binaires Windows.
ext_for() {
	if [[ "$1" == "windows" ]]; then
		printf '%s' ".exe"
	fi
}

# known_target dit si le nom figure dans la liste des cibles.
known_target() {
	local name=$1 line
	for line in "${targets[@]}"; do
		# Le troisième champ est le nom public de la plateforme.
		if [[ "${line##* }" == "$name" ]]; then
			return 0
		fi
	done
	return 1
}

# build_target compile le client, et le serveur seulement pour Linux.
# Le serveur est prévu pour Linux.
# Le dossier de sortie est recréé, donc une ancienne adresse ou un binaire
# périmé ne reste pas à côté du résultat.
build_target() {
	local goos=$1 goarch=$2 name=$3
	local ext dir
	ext=$(ext_for "$goos")
	dir="$out/$name"
	rm -rf "$dir"
	mkdir -p "$dir"
	echo "==> $name"
	local ldflags
	ldflags="-s -w $(bash "$root/scripts/version-ldflags.sh")"
	if [[ "$goos" == "linux" ]]; then
		GOOS="$goos" GOARCH="$goarch" CGO_ENABLED=0 \
			go build -ldflags="$ldflags" -o "$dir/f2f-server$ext" ./cmd/server
	fi
	GOOS="$goos" GOARCH="$goarch" CGO_ENABLED=0 \
		go build -ldflags="$ldflags" -o "$dir/f2f-client$ext" ./cmd/client
}

# write_sums écrit builds/SHA256SUMS pour tous les binaires présents.
write_sums() {
	local sums="$out/SHA256SUMS"
	: >"$sums"
	local f
	while IFS= read -r f; do
		# Chemin relatif à builds/, pour que la vérification se fasse depuis ce dossier.
		(cd "$out" && sha256sum "${f#"$out"/}") >>"$sums"
	done < <(find "$out" -type f ! -name SHA256SUMS | sort)
}

selected=("$@")
if ((${#selected[@]} == 0)); then
	selected=()
	for line in "${targets[@]}"; do
		selected+=("${line##* }")
	done
fi

for name in "${selected[@]}"; do
	if ! known_target "$name"; then
		echo "cible inconnue : $name" >&2
		usage
		exit 1
	fi
done

mkdir -p "$out"
for name in "${selected[@]}"; do
	for line in "${targets[@]}"; do
		read -r goos goarch tname <<<"$line"
		if [[ "$tname" == "$name" ]]; then
			build_target "$goos" "$goarch" "$tname"
		fi
	done
done

write_sums
echo
echo "Binaires dans $out"
find "$out" -type f ! -name SHA256SUMS | sort | sed "s|$out/||"
