# Bot et modération du serveur

> **Pages liées :** [guide administrateur](ADMIN-GUIDE.md) · [configuration](CONFIG.md) · [modération du mur](../moderateurs/WALL-MODERATION.md)

Sans `ollama_url`, le bot garde ses commandes et ne génère pas de réponse. L’endpoint peut être local (serveur f2f) ou distant (endpoint dédié). En local, l’exemple est `http://127.0.0.1:11434`. Sur Internet, l’exemple est `https://ollama.example`.

## Modèles

- `ollama_model` : modèle standard. Sans cette clé, le serveur demande `ministral-3:3b`.
- `ollama_expert_model` : profil proposé aux membres. Vide, ou identique au modèle standard, le choix est désactivé.
- `ollama_transcribe_model` : vide, la transcription est désactivée. Un WAV fait au plus 256 Mio et 7200 secondes.
- `allow_transcribe` : `false` désactive la transcription même lorsqu’un modèle audio est nommé. Défaut `true`.
- `ollama_num_ctx`, `ollama_expert_num_ctx` et `ollama_transcribe_num_ctx` : `0` laisse l’endpoint choisir. Une valeur de 256 à 1048576 est répétée à chaque appel de ce modèle. `ollama_decision_num_ctx` est conservé, mais la route décisionnelle n’applique pas `num_ctx`.
- `ollama_decision_model` : (paramètre expérimental, inutilisé) chargé s’il est configuré. Les évaluations YES/NO restent sur le modèle standard.

Au démarrage, le serveur charge le modèle standard, y compris lorsque `ollama_num_ctx` vaut `0`. Le profil expert est chargé lorsqu’un membre le sollicite. Le modèle audio est chargé lorsqu’un participant coche la case de transcription sur la page vocale. Il reste chargé pendant l’appel, puis il est déchargé 8 minutes après que le dernier participant concerné a signalé la fin de l’appel. Si cette fin n’est pas signalée, le serveur le décharge au bout de 2 heures, durée maximale d’un enregistrement. Le serveur vérifie ensuite les modèles chaque minute. `/info llm` indique l’état, sans l’adresse de l’endpoint.

Le modèle standard accepte deux générations à la fois, et une demande par membre toutes les 5 secondes. Le profil expert accepte quatre générations, et une demande par membre toutes les 4 secondes.

## Mur

`mod_level` vaut `off`, `warn`, `censor` ou `ban`. `ban` retire le droit de publier sur le mur ; il n’exclut pas le membre. `mod_prompt` décrit la règle. Sans ce champ, la règle par défaut refuse le sexe explicite, la violence, les menaces et la haine.

Au niveau `warn`, un message refusé par le modèle est publié. Le serveur délivre alors un ticket à usage unique. Le client de l’auteur chiffre le signalement, et le serveur l’ajoute au mur sous l’identité du bot. Cette identité est une clé Ed25519 conservée dans la base ; la clé privée n’est pas publiée. `GET /v1/info` expose seulement `bot_peer`. Le signalement apparaît dans la liste du modérateur, signé par le bot. Sans modèle disponible, le repli par mots-clés n’ouvre pas ce ticket.

Si le modérateur définit aussi un niveau ou une règle, le plus strict l’emporte. Si l’endpoint est configuré mais indisponible, la publication est refusée. Sans endpoint, une courte liste de mots-clés s’applique.

`review_reported`, désactivé par défaut, envoie à l’assistant le texte d’un message signalé.

Le créateur de la communauté reste son modérateur. `theme_moderators` ne concerne que les thèmes envoyés.
