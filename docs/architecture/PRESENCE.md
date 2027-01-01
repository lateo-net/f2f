# Présence

> **Pages liées :** [protocole](PROTOCOL.md) · [pair-à-pair](P2P.md)

Seul `POST /v1/presence` inscrit un pair. Les lectures sensibles exigent une présence courante et la preuve de communauté. Si une de ces lectures répond `403` `not a member`, le client renvoie la présence et rejoue la requête une fois. Un refus `banned` ou `peer is silenced` n’est pas rejoué.

La signature pair couvre `endpoint|public_endpoint|public_key`, plus le pseudonyme s’il n’est pas vide. `public_ip` est déduit par le serveur. Le corps est limité à 16 Kio. Un port hors de `client_ports`, ou inférieur ou égal à 1024, répond `403` `port not allowed`.

`version` et `compat` ne sont pas signés. Le client courant annonce `compat` `1`. Une réponse acceptée porte `X-F2f-Version`, et peut porter `X-F2f-Index-Refresh`, `X-F2f-Index-Held`, `X-F2f-Wall-Rev`, `X-F2f-Signal`, `X-F2f-Themes`, `X-F2f-Secret-Gen` et `X-F2f-Secret-Due`.

`GET /v1/peers` et `GET /v1/peer-events` renvoient `version` et `compat`. Un pair incompatible n’est pas recomposé tant que ce numéro n’a pas changé ou que le pair n’a pas quitté. `GET /v1/peer-events` attend jusqu’à 16 secondes. Un pair tient une attente par communauté. Une adresse en tient au plus 16.

Le client attend jusqu’à 16 secondes `GET /v1/info` et les autres lectures courtes. La réponse publique contient notamment `client_ports`, `themes_rev`, `peer_events_hold`, `version`, `compat`, les plafonds, `client_updates` et `bot_peer`. `bot_peer` est l’identifiant du bot ; la clé privée reste sur le serveur. `index_memory`, `exposure` et `exposure_port` ne sont renvoyés qu’au créateur signé. Chaque avertissement de `exposure` porte un code, une gravité `high`, `moderate` ou `low`, et le port seulement lorsqu’il le nomme. `hooks` indique si les webhooks de forge sont autorisés. `files` indique si la recherche et le partage de fichiers sont autorisés.

`GET /v1/terms` est public, plafonné à 8 192 caractères. Le client livré bloque l’interface tant que le texte n’est pas accepté. Le serveur n’impose pas cette acceptation sur les autres routes.

La présence est en mémoire, avec une durée de 128 secondes, renouvelée toutes les 8 secondes. Les routes locales `/v1/metrics`, `/v1/alert` et `/v1/blocklist/update` exigent un pair TCP local et une adresse visiteur en boucle locale.
