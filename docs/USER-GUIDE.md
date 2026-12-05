# Guide utilisateur f2f

Bienvenue dans f2f, une application friend-to-friend sécurisée et simple.

## Principes importants

- **Le secret de communauté est la clé de tout.**  
  Quiconque connaît le nom + le secret peut rejoindre la communauté.
- Le serveur ne voit jamais le secret, ni le contenu des fichiers, ni le mur en clair.
- Les communautés sont strictement isolées les unes des autres.

## Premiers pas

1. Ouvre l’interface : http://127.0.0.1:1337/?token=...  
   (le token est affiché dans les logs du client)
2. Vérifie l’adresse du serveur dans la section **Serveur**
3. Choisis ta langue (Français par défaut)

## Créer ou rejoindre une communauté

### Création

1. Section **Communautés** → formulaire d’ajout
2. Choisis un **nom** lisible (ex. `famille`, `projet-x`)
3. Choisis un **secret fort** (voir ci-dessous)
4. L’interface vérifie d’abord si l’admin autorise les créations
5. Si oui, un proof-of-work est calculé (quelques secondes)
6. Le serveur valide le secret et approuve la communauté

Si l’admin a désactivé les créations, un message clair s’affiche.

### Secret fort (obligatoire)

Le client **et le serveur** refusent les secrets trop faibles.

Règles :
- **Minimum 18 caractères** (24+ recommandé pour les passphrases)
- Doit contenir des lettres
- Les **espaces sont acceptés et encouragés** (passphrases)
- Les chiffres sont recommandés (obligatoires si la passphrase fait moins de 24 caractères)

**Privilégie les passphrases** : plus faciles à retenir et souvent plus entropiques qu’un mot de passe court complexe.

Exemples **mauvais** : `azerty`, `password123`, `famille2024`

Exemples **bons** (passphrases) :
- `mon chat mange des croquettes bleues en 2026`
- `correct horse battery staple with 42`
- `le soleil brille sur la montagne verte aujourd'hui`

**Conseil** : une phrase longue et unique que toi seul connais est souvent meilleure qu’une chaîne aléatoire difficile à retenir. Partage-la uniquement par un canal sûr.

### Rejoindre une communauté existante

- Via le bouton **Inviter** d’un membre (copie le secret)
- Ou en important un fichier `.f2finvite`

## Inviter quelqu’un

Dans la liste des communautés, bouton **Inviter**.  
Cela copie le nom, le secret et un lien `f2f://...` dans le presse-papier.  
Tu peux aussi télécharger un fichier `.f2finvite`.

Envoie-le uniquement à des personnes de confiance.  
**Le fichier contient le secret en clair** : traite-le comme sensible.

## Langue et apparence

### Langue
- Défaut : **français** (fr_FR)
- Changement dans la section **Langue** de l’interface (Français / English)

### Templates (expérimental)

Fonctionnalité **expérimentale** et optionnelle.
- Section **Apparence**, distincte de la langue
- Sélecteur du template actif
- À côté : formulaire d’**upload d’archive** (.zip contenant `index.html` et/ou `style.css`)
- Le template sélectionné est appliqué immédiatement (CSS injecté dans l’interface)
- Les templates sont **globaux** sur le serveur (non liés à une communauté)
- Le serveur vérifie strictement le contenu
- Voir `TEMPLATE-GUIDE.md`

## Partager des fichiers

1. Ajoute un répertoire dans « Répertoires partagés »
2. Tu peux le restreindre à **une seule communauté** (champ optionnel)
   - Vide = partagé avec toutes tes communautés
   - Renseigné = visible uniquement dans cette communauté
3. Le client surveille les ajouts (toutes les 5 minutes par défaut, paramétrable)
4. L’index local est conservé sur disque (`f2f-index.json`) et mis à jour de façon **incrémentale** (seuls les fichiers nouveaux, modifiés ou supprimés sont retraités)
5. L’index est poussé au serveur uniquement au démarrage et quand tu ajoutes un répertoire
5. Les recherches interrogent toujours les pairs (l’index serveur n’est qu’un accélérateur)
6. Les fichiers identiques (même hash) n’apparaissent qu’une fois
7. Les téléchargements sont repris automatiquement et peuvent être multi-sources

## Chat et mur

- **Live chat** : messages éphémères entre pairs connectés
- **Mur permanent** : stocké chiffré sur le serveur, visible par tous les membres
- Créateur : bouton **Supprimer** sur les messages du mur
- Autres : bouton **Signaler**
- Option : le bot peut supprimer automatiquement les messages signalés après réévaluation

## Modération

### Actions du créateur de communauté

Dans la liste des pairs, le créateur dispose de trois actions :

| Action | Effet |
|--------|--------|
| **Silence** | Le pair ne peut plus envoyer de messages (chat et mur) pendant une durée donnée |
| **Kick** | Déconnexion immédiate ; le pair peut se reconnecter |
| **Ban** | Exclusion permanente de la communauté |

Le silence est temporaire (durée choisie côté serveur, défaut 1 h).  
Un pair silencé reste visible mais ses messages sont rejetés.

### Modération automatique (bot, expérimental)

Si le serveur a Ollama activé (fonctionnalité **expérimentale**), le bot peut évaluer les messages.

### Exemples de prompts

**Familial / tout public**
```
Cette communauté est familiale et tout public.
Interdis : contenu sexuel, violence graphique, drogue, insultes, harcèlement.
Autorise : humour léger, discussions quotidiennes, entraide.
Réponds uniquement YES ou NO.
```

**Entre amis (humour large)**
```
Communauté d’amis proches. On peut rire de tout, y compris de l’humour noir et des blagues graveleuses, 
tant que personne n’est personnellement attaqué ou harcelé.
Interdis uniquement : menaces réelles, doxxing, contenu illégal.
Réponds uniquement YES ou NO.
```

**Professionnel / projet**
```
Espace de travail. Ton professionnel et respectueux.
Interdis : hors-sujet excessif, insultes, contenu NSFW, spam.
Autorise : discussions techniques, feedback constructif, humour léger.
Réponds uniquement YES ou NO.
```

**Créatif / art**
```
Communauté artistique. Le nu artistique et les thèmes matures sont acceptés dans un contexte créatif.
Interdis : pornographie explicite non sollicitée, harcèlement, contenu illégal.
Réponds uniquement YES ou NO.
```

**Strict / anti-spam**
```
Tolérance zéro pour le spam, les liens suspects, les majuscules excessives et les messages répétitifs.
Interdis aussi les insultes et le contenu haineux.
Réponds uniquement YES ou NO.
```

### Où les définir

- **Admin** : champ `mod_prompt` dans `f2f-server.json`
- **Créateur de communauté** : `POST /v1/community/mod` avec `level` + `prompt`

## Backup distribué (expérimental)

Fonctionnalité en cours de développement.

- Tu peux **offrir** un quota (en Go) à une communauté
- Tu peux **demander** la sauvegarde d’un répertoire (qui ne doit pas être un partage ordinaire)
- L’espace disponible par membre sera affiché plus tard
- Le chiffrement et la réplication effective arriveront dans une prochaine version

## Mode fallback

Si la connexion directe échoue, le client bascule en mode relay :
- Chat et mur continuent de fonctionner
- Le partage de fichiers est désactivé
- Un avertissement s’affiche dans l’interface

## Notifications

- **Linux** : `notify-send` s’il est disponible
- **Windows 10/11** : toasts natifs via PowerShell
- Déclencheurs : téléchargement terminé, message privé
- Silencieuses en cas d’échec (outil manquant ou bloqué)

## Bonnes pratiques

- Utilise un secret unique par communauté
- Ne partage jamais le secret sur un canal public
- Vérifie de temps en temps la liste des pairs
- Si tu es le créateur, tu peux **silence**, kick ou ban un pair indésirable
- Garde le client en mode daemon pour rester joignable

## En cas de problème

- Vérifie que le serveur est joignable (section Serveur dans l’UI)
- Regarde les logs du client
- En mode relay, les fichiers ne passent pas : attends une connexion directe
