#!/bin/sh
# Relance f2f-server s'il est arrêté. Le chargement du wrapper WSGI le
# démarre aussi, puis chaque requête vérifie qu'il répond. Cette tâche le
# remet en route si l'hébergeur tue les processus entre deux visites.
#
# crontab -e
# * * * * * $HOME/f2f/f2f_cron.sh

set -eu
APP_DIR="${F2F_HOME:-$HOME/f2f}"
cd "$APP_DIR"
export F2F_HOME="$APP_DIR"
exec python3 -c 'import wrapper_wsgi; wrapper_wsgi.ensure_server()'
