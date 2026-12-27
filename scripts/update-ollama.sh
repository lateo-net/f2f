#!/usr/bin/env bash
# Télécharge et exécute l'installateur officiel d'Ollama.
# Utilise --dry-run pour vérifier le déroulé sans exécuter l'installateur.

set -euo pipefail

# Couleurs uniquement dans un terminal interactif, sauf si NO_COLOR est défini.
if [[ -t 1 && -z "${NO_COLOR:-}" ]]; then
    C_RESET=$'\033[0m'
    C_BLUE=$'\033[34m'
    C_GREEN=$'\033[32m'
    C_YELLOW=$'\033[33m'
    C_RED=$'\033[31m'
else
    C_RESET=''
    C_BLUE=''
    C_GREEN=''
    C_YELLOW=''
    C_RED=''
fi

info() {
    printf '%b%s%b\n' "$C_BLUE" "$*" "$C_RESET"
}

step() {
    printf '%b==>%b %s\n' "$C_GREEN" "$C_RESET" "$*"
}

warn() {
    printf '%b%s%b\n' "$C_YELLOW" "$*" "$C_RESET" >&2
}

error() {
    printf '%b%s%b\n' "$C_RED" "$*" "$C_RESET" >&2
}

usage() {
    cat <<'EOF'
Usage: scripts/update-ollama.sh [--dry-run]

Télécharge et exécute l'installateur officiel d'Ollama.

Options:
  --dry-run  Télécharge l'installateur sans l'exécuter.
  -h, --help Affiche cette aide.

Variable d'environnement:
  OLLAMA_INSTALL_URL  URL de l'installateur (HTTP ou HTTPS par défaut).
EOF
}

fail() {
    error "$*"
    exit 1
}

dry_run=0
while (($#)); do
    case "$1" in
        --dry-run)
            dry_run=1
            shift
            ;;
        -h|--help)
            usage
            exit 0
            ;;
        *)
            error "Option inconnue : $1"
            usage >&2
            exit 2
            ;;
    esac
done

for tool in curl sh mktemp; do
    if ! command -v "$tool" >/dev/null 2>&1; then
        fail "Outil requis introuvable : $tool"
    fi
done

url="${OLLAMA_INSTALL_URL:-https://ollama.com/install.sh}"
case "$url" in
    https://*|http://*) ;;
    *)
        fail "OLLAMA_INSTALL_URL doit utiliser HTTP ou HTTPS."
        ;;
esac

step "Mise à jour d’Ollama"
info "Téléchargement de l’installateur…"

tmp=$(mktemp "${TMPDIR:-/tmp}/ollama-install.XXXXXX")
trap 'rm -f -- "$tmp"' EXIT

if ! curl -fsSL --retry 3 --connect-timeout 10 --max-time 120 "$url" -o "$tmp"; then
    fail "Impossible de télécharger l’installateur Ollama."
fi
if [[ ! -s "$tmp" ]]; then
    fail "L’installateur téléchargé est vide."
fi

if ((dry_run)); then
    info "Mode simulation : l’installateur n’a pas été exécuté."
    exit 0
fi

step "Exécution de l’installateur Ollama"
sh "$tmp"
step "Installation terminée"
info "Vérifie l’installation avec : ollama list"
