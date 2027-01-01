# Création et renouvellement

> **Pages liées :** [protocole](PROTOCOL.md) · [communautés](../utilisateurs/COMMUNITIES.md)

`GET /v1/community/challenge` renvoie un défi de 16 octets, valable 3 minutes, consommé à la création. L’émission est limitée à une rafale de 4, puis 1 par seconde et par adresse.

`POST /v1/community/create` exige ce défi et une preuve de travail de 26 bits. Le corps porte la clé publique, jamais le nom ni le secret. Le pair signataire devient le créateur. `allow_create: false` répond 403.

`POST /v1/community/rotate` est réservé au modérateur présent, au plus tous les 32 jours. L’ancienne clé reste acceptée jusqu’au renouvellement suivant. `GET /v1/community/rekey` renvoie le blob. Le modérateur réécrit ensuite le mur, les sondages et les idées.

Une invitation version 3 masque le nom, le secret, l’identifiant, l’adresse du serveur et la somme de contrôle. Ce masquage n’est pas un chiffrement. Une invitation version 1 en clair, et une invitation version 2 qui ne masque que le secret, restent acceptées.

Un membre peut quitter, y compris s’il est banni. Si le créateur quitte, le rôle s’ouvre. Un autre membre le reprend avec `/claim`. Le créateur peut aussi transférer le rôle à un pair présent et non banni.
