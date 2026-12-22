# Mission Master — Sécurisation du cycle de vie des projets et harmonisation des CLI Agentbus et Busmon

**Destinataire** — Master
**Priorité initiale** — P0, confidentialité et isolation des projets
**Reviewer indépendant obligatoire après codage** — Codex (`codex`)

## 1. Contexte et origine de la mission

Master, prends en charge la conception détaillée, le découpage, l’orchestration du développement, les tests et la livraison selon les procédures du projet.

Un audit indépendant réalisé par Codex sur Agent-bus Monitor a mis en évidence deux sujets majeurs.

1. Un défaut de confidentialité lors de la suppression puis de la recréation d’un projet portant le même nom.
2. Une incohérence dans la répartition des responsabilités et des arguments entre les CLI `agentbus` et `busmon`.

L’utilisateur a constaté le défaut de confidentialité. Codex l’a reproduit avec un serveur Redis isolé et un historique synthétique.

- Version auditée `v0.36.0-264-g674d06436`
- Révision Git auditée `674d064360f05a7850f156ef1cc3c041cb66a576`
- Worktree local `/data/projects/agent-bus-monitor/.worktrees/audit-project-archive/`
- [Note technique locale de Codex](memory/lessons/2026-12-22-project-archive-reuse.md)

La note est locale et non commitée au moment de la transmission. Consulte-la si elle est toujours disponible et préserve les modifications existantes. Vérifie les constats sur la révision actuelle de `dev`.

**Réserve Codex à la review indépendante après le développement. Ne lui attribue aucune tâche d’implémentation de cette mission.**

## 2. Objectifs stratégiques

### Agentbus

Agentbus devient le point central de l’administration et des opérations métier. Il prend en charge les fonctions suivantes.

- Cycle de vie des projets, création, démarrage, arrêt, suppression et purge.
- Services, agents, communications interagents et missions.
- Sauvegardes, restaurations et gestion des données persistantes.
- Sécurité, autorisations, automatisation et interfaces scriptables.

Les différents services démonisés existants peuvent rester indépendants.

### Busmon

Busmon reste l’interface utilisateur interactive. Il assure les fonctions suivantes.

- Dashboard, navigation, chat, board et Kanban.
- Consultation de l’historique et pilotage des projets.
- Confirmations interactives, présentation des opérations et de leurs résultats.

Busmon doit déclencher les opérations administratives à travers une logique métier commune avec Agentbus. Élimine la duplication des opérations destructives et de leurs validations de sécurité entre les deux exécutables.

## 3. Priorité P0 — Correction du défaut de confidentialité

### SEC-01 — Réapparition des conversations après suppression

#### Scénario constaté

1. Créer un projet nommé `demo`.
2. Converser avec Master.
3. Laisser la conversation s’archiver.
4. Supprimer le projet avec Busmon.
5. Recréer un nouveau projet nommé `demo`.
6. Ouvrir Busmon.
7. Appuyer sur `W` pour communiquer avec Master.
8. Constater la réapparition des conversations du précédent projet.

#### Reproduction de Codex

Le test isolé a exercé le cœur de la suppression et les fonctions de chargement et de filtrage du chat. Il a confirmé que la suppression Redis pouvait réussir et que les anciennes conversations restaient accessibles. Il reste à tester le parcours clavier complet.

```text
Redis keys remaining: 0
Old archived chat visible: YES
```

L’historique est enregistré par défaut dans un répertoire local déterminé par le nom du projet.

```text
~/.local/state/agentbus/<project>/history/
```

La suppression actuelle du projet laisse cet historique accessible à une future instance homonyme. Traite ce défaut comme une priorité P0 de confidentialité et d’isolation des données, de la famille [CWE-226](https://cwe.mitre.org/data/definitions/226.html). Le test porte sur un même compte système. L’accès par un autre utilisateur système reste à vérifier.

#### Fichiers identifiés pendant l’audit

```text
cmd/busmon/chat.go
cmd/busmon/history_page.go
cmd/busmon/main.go
cmd/busmon/projects_delete.go
cmd/agentbus/historycmd.go
cmd/agentbus/economycmd.go
service/paths.go
projfiles/projfiles.go
history/archive.go
history/archiveid.go
dispatch/history.go
bus/archiveid.go
bus/deletequiet.go
internal/busarchive/
```

Complète cette liste en vérifiant les autres chemins de lecture et d’écriture sur la révision actuelle de `dev`.

### SEC-02 — Identité unique des projets

Mets en place une identité unique et persistante par instance de projet. La réutilisation du même nom après suppression doit systématiquement produire une nouvelle identité.

```text
Projet initial
  name       = trading
  project_id = 8b732e41-...

Projet recréé
  name       = trading
  project_id = 42ca71f9-...
```

Le nom reste l’identifiant fonctionnel utilisé dans la CLI. L’identifiant interne constitue la référence d’isolation des données.

#### Contraintes impératives

- Générer l’identifiant lors de la création effective du projet.
- Garantir une attribution atomique en cas de créations concurrentes.
- Conserver cette identité pendant les redémarrages normaux, les suspensions et les reprises.
- Attribuer une nouvelle identité après suppression et recréation.
- Isoler les brokers et les projets homonymes.
- Assurer le fonctionnement multi-hôtes.
- Protéger la nouvelle instance contre les anciens dispatchers encore actifs.
- Gérer explicitement les restaurations et les projets antérieurs à cette évolution.

#### Stockage envisagé

Une organisation équivalente est acceptable si elle garantit les mêmes propriétés.

```text
~/.local/state/agentbus/
└── projects/
    └── <project_id>/
        ├── history/
        ├── logs/
        ├── cursors/
        └── metadata/
```

Rattache les informations du projet à son identité réelle. Un mécanisme d’identification des archives existe déjà dans `history/archiveid.go` et `dispatch/history.go`. Le dispatcher peut republier l’identifiant d’une archive conservée sur disque. La seule vérification de cet identifiant dans Busmon est donc insuffisante.

**Une archive résiduelle ne doit jamais pouvoir réattribuer son identité à un projet nouvellement créé.**

### SEC-03 — Inventaire complet des données persistantes

Avant de développer la solution définitive, établis une cartographie de toutes les données liées à un projet. Vérifie au minimum les catégories suivantes.

- Clés Redis, streams, groupes de consommateurs et messages en attente.
- Archives JSONL, conversations humaines, identifiants des messages envoyés et curseurs de lecture.
- Caches locaux, journaux, rapports, demandes et corps archivés.
- Décisions de review, verdicts et gates.
- Missions, tâches planifiées et snapshots.
- Fichiers de configuration, templates, services systemd et launchd, fichiers d’environnement.
- Sessions des agents, sessions des fournisseurs IA, holders et terminaux.
- Worktrees, sauvegardes et données présentes sur d’autres hôtes.
- Éventuels index de code ou bases de connaissances dédiés au projet.
- Permissions et ACL spécifiques au projet.

Pour chaque catégorie, documente son emplacement, son propriétaire, son mécanisme d’identification, sa durée de conservation, son comportement après `reset`, `delete`, `purge` et restauration ainsi que son éventuel partage avec d’autres projets.

Aucune donnée d’un ancien projet ne doit être automatiquement réinjectée dans un nouveau projet homonyme.

### SEC-04 — Migration des projets existants

La mise à jour doit préserver les projets existants. Prévois une migration idempotente, documentée, testable, rejouable après interruption, sans perte silencieuse de données et compatible avec les installations multi-hôtes.

En cas d’impossibilité de prouver l’appartenance d’une ancienne archive à un projet, place cette archive en quarantaine logique et propose une récupération explicite à l’administrateur. N’utilise jamais la seule correspondance du nom pour rattacher une archive ambiguë.

Prévois également la compatibilité ou le refus explicite des versions anciennes susceptibles de contourner le nouveau mécanisme.

## 4. Priorité P1 — Cycle de vie complet des projets

Introduis dans Agentbus trois opérations distinctes. Les syntaxes de cette mission décrivent le contrat cible. Vérifie leur disponibilité avant toute utilisation.

### 4.1. RESET

```bash
agentbus -p trading reset
```

Réinitialise les flux d’activité du projet existant selon un périmètre clairement documenté.

- Conserve l’identité du projet, les services, la configuration et les données nécessaires au fonctionnement.
- Annonce clairement le traitement des historiques.
- Préserve les protections actuelles sur les données d’audit et de review.
- Présente les éléments conservés et supprimés avant confirmation.

La commande doit indiquer les limites de l’effacement.

### 4.2. DELETE

```bash
agentbus -p trading delete
```

Supprime un projet de l’environnement opérationnel tout en permettant une récupération volontaire.

- Vérifie l’état du projet et refuse la suppression d’un projet actif selon les garanties existantes.
- Effectue une sauvegarde préalable et vérifie son succès.
- Supprime les clés Redis et les services concernés.
- Nettoie les configurations spécifiques et retire l’identité active.
- Isole les anciens historiques et les autres données résiduelles.
- Conserve explicitement la sauvegarde de récupération.
- Identifie les autres machines concernées et effectue une vérification finale.

Une recréation avec le même nom doit démarrer avec une identité neuve et un chat vide.

### 4.3. PURGE

```bash
agentbus -p trading purge
```

Efface les données gérées par Agent-bus appartenant exclusivement au projet concerné, dans les limites techniques et de conservation applicables.

- Dresse un inventaire préalable.
- Supprime les données opérationnelles, les historiques locaux, les archives concernées et les caches dédiés.
- Supprime les sauvegardes exclusivement rattachées au projet lorsque leur suppression est autorisée.
- Nettoie les données résiduelles identifiées.
- Effectue une vérification finale et détaille les éléments conservés et les raisons de leur conservation.

#### Garanties impératives

- Ne jamais supprimer le dépôt Git principal ni les données d’un autre projet.
- Préserver les sauvegardes partagées contenant des données d’autres projets.
- Valider les chemins avant les opérations destructives. Ne jamais suivre aveuglément un lien symbolique ou supprimer arbitrairement un répertoire utilisateur.
- Préserver les données soumises à une obligation de conservation.
- Signaler explicitement une réussite partielle lorsque des machines ou données restent hors de portée.
- Maintenir les restrictions empêchant les agents de déclencher les opérations réservées à la personne.
- Ne pas introduire de contournement générique avec `--force`.

Précise le traitement d’une purge demandée après un `delete`, notamment la manière de désigner sans ambiguïté une ancienne instance lorsque son nom a déjà été réutilisé.

## 5. Priorité P1 — Uniformisation des CLI

### 5.1. Convention générale

```text
agentbus -p <project> <command> [options]
busmon -p <project> [options]
```

Réserve `-p` à la sélection du projet dans le contexte global des deux exécutables. Accepte de manière uniforme `-p trading` et `--project trading`. Maintiens les anciennes syntaxes pendant une période de transition documentée.

### 5.2. Arguments globaux communs

| Court | Long | Fonction |
|---|---|---|
| `-p` | `--project` | Projet |
| `-H` | `--host` | Hôte Redis |
| `-u` | `--url` | URL Redis |
| `-h` | `--help` | Aide |
| `-V` | `--version` | Version |

Inventorie d’abord toutes les collisions entre arguments courts globaux et locaux. Dans `agentbus history -u`, le raccourci `-u` désigne actuellement `--until`. Préserve les scripts existants et définis des règles d’analyse non ambiguës.

Veille à ce que les options présentes dans le corps d’un message, d’un rapport ou d’une directive restent du texte.

### 5.3. Sélection du projet

Pour les opérations ordinaires, conserve une résolution explicite et documentée dans cet ordre.

1. `-p` ou `--project`.
2. `AGENT_BUS_PROJECT`.
3. Contexte autorisé propre à la commande.

Busmon peut reprendre le dernier projet utilisé lors d’une ouverture interactive.

Pour les opérations destructives, exige une cible explicitement fournie sur la ligne de commande. Les commandes suivantes doivent être refusées en l’absence de cible explicite, même si la variable d’environnement ou le dernier projet utilisé sont disponibles.

```bash
agentbus reset
agentbus delete
agentbus purge
```

Les syntaxes historiques explicitement ciblées pourront être maintenues pendant la transition. Refuse les cibles contradictoires sans aucune modification, par exemple `agentbus -p projet-a delete projet-b`.

## 6. CLI Agentbus cible

### Gestion des projets

```bash
agentbus projects
agentbus projects --json

agentbus -p trading create
agentbus -p trading up
agentbus -p trading down
agentbus -p trading restart

agentbus -p trading suspend
agentbus -p trading resume

agentbus -p trading info
agentbus -p trading health

agentbus -p trading reset
agentbus -p trading delete
agentbus -p trading purge

agentbus -p trading backup
agentbus -p trading restore <archive>
```

Précise les responsabilités respectives des commandes existantes `start`, `up` et de la nouvelle commande `create` afin d’éviter les doublons fonctionnels.

### Gestion de l’ensemble des projets

Rends explicite la portée globale des opérations administratives qui touchent plusieurs projets.

```bash
agentbus suspend --all
agentbus resume --all
```

Étudie la migration du comportement actuel de `suspend` sans projet. Aucune modification potentiellement destructive ne doit intervenir silencieusement.

### Options administratives

Uniformise les options suivantes lorsqu’elles sont pertinentes et documente les commandes concernées.

```text
--dry-run
-y, --yes
--json
--verbose
--quiet
--all
```

L’option `--yes` doit préserver les validations de sécurité, les restrictions d’identité, les vérifications d’activité et les protections contre les suppressions accidentelles.

### Prévisualisation

```bash
agentbus -p trading delete --dry-run
agentbus -p trading purge --dry-run
agentbus -p trading delete --dry-run --json
```

Exemple de présentation indicative.

```text
PROJECT DELETION

Project       trading
Project ID    8b732e41-...
Broker        redis-local
State         asleep

REMOVE
  Redis project keys
  Local services
  Active project configuration

ISOLATE
  Conversation history
  Local project state

KEEP
  Recovery backup
  Git repository

REMOTE HOSTS
  1 host requires verification

No changes made.
```

Le mode `--dry-run` ne doit produire aucune modification durable ni déclencher une sauvegarde ou une suppression. Prévois aussi une sortie structurée exploitable par des scripts.

## 7. CLI Busmon cible

```bash
busmon
busmon -p trading
busmon -p trading --theme dark
busmon -p trading --limit 500
busmon -p trading --as jean
busmon --projects
```

### Arguments cibles

| Court | Long | Fonction |
|---|---|---|
| `-p` | `--project` | Projet |
| `-H` | `--host` | Hôte Redis |
| `-u` | `--url` | Connexion Redis |
| `-t` | `--theme` | Thème |
| `-n` | `--limit` | Historique initial |
| `-a` | `--as` | Identité humaine |
| `-l` | `--projects` | Sélecteur de projets |
| | `--page` | Page initiale |
| | `--readonly` | Consultation seule |
| `-h` | `--help` | Aide |
| `-V` | `--version` | Version |

Étudie les évolutions suivantes.

```bash
busmon -p trading --page board
busmon -p trading --page chat
busmon -p trading --page history
busmon -p trading --readonly
```

Le mode `--readonly` devra empêcher les opérations d’écriture couvertes par son contrat, y compris les raccourcis clavier et les actions indirectes. Documente les éventuelles écritures techniques nécessaires au fonctionnement.

### Arguments à déprécier progressivement

| Argument actuel | Remplacement cible |
|---|---|
| `-d, --delete` | `agentbus -p projet delete` |
| `-r, --reset` | `agentbus -p projet reset` |
| `-y, --yes` | Confirmation administrée par Agentbus |
| `-k, --new` | Assistant interactif ou `agentbus -p projet create` |
| `-f, --from` | Argument interne de navigation |

Préserve toutes les actions administratives dans l’interface interactive de Busmon pendant et après la transition.

## 8. Architecture technique commune

Propose une architecture Go partagée pour centraliser les opérations. L’arborescence suivante est illustrative. Réutilise les packages existants dès que cela est pertinent.

```text
cmd/
├── agentbus/
└── busmon/

internal/
├── project/
│   ├── identity.go
│   ├── lifecycle.go
│   ├── inventory.go
│   ├── reset.go
│   ├── delete.go
│   ├── purge.go
│   ├── migration.go
│   └── validation.go
└── cli/
    ├── global.go
    └── project.go
```

Respecte les principes suivants.

- Une seule logique métier commune, une seule définition des opérations destructives et une seule politique de validation des cibles.
- Des protections équivalentes entre CLI et TUI.
- Une séparation entre logique métier et affichage, testable indépendamment de l’interface.
- Des erreurs structurées et une gestion explicite des échecs partiels.
- Préservation des contrôles de sécurité existants, notamment les ACL, les restrictions sur les appels provenant des agents et les vérifications atomiques Redis.

Ne réduis aucune des garanties existantes de `DeleteProjectIfQuiet`.

## 9. Compatibilité et non-régression

Avant toute modification du parsing ou des syntaxes, inventorie les consommateurs internes et externes connus.

- Scripts d’installation et scripts shell.
- Services systemd et launchd.
- Templates, instructions des agents et règles d’autorisation des clients IA.
- Commandes générées dynamiquement, appels internes de Busmon et commandes de supervision.
- Procédures de sauvegarde et de restauration.
- Workflows CI et tests existants.
- Documentation et exemples du README.

Prévois une stratégie de dépréciation progressive et documentée. Les avertissements ne doivent pas corrompre les sorties JSON ni casser les consommateurs automatisés. Préserve les syntaxes historiques utilisées en production pendant la transition.

## 10. Tests obligatoires et critères d’acceptation

### A. Isolation et confidentialité

| ID | Test | Résultat attendu |
|---|---|---|
| SEC-T01 | Suppression puis recréation homonyme | Chat vide |
| SEC-T02 | Redémarrage normal | Historique conservé |
| SEC-T03 | Suspension puis reprise | Historique conservé |
| SEC-T04 | Deux brokers, même nom | Isolation complète |
| SEC-T05 | Deux projets distincts | Aucune contamination |
| SEC-T06 | Ancienne archive résiduelle | Aucun rattachement automatique |
| SEC-T07 | Ancien curseur résiduel | Aucun rattachement automatique |
| SEC-T08 | Ancien dispatcher encore actif | Aucune écriture dans la nouvelle instance |
| SEC-T09 | Identité absente ou corrompue | Refus ou quarantaine sûre |
| SEC-T10 | Projet existant après migration | Données légitimes préservées |
| SEC-T11 | Créations concurrentes | Identité cohérente |
| SEC-T12 | Restauration volontaire | Historique restauré selon la politique définie |
| SEC-T13 | Lecture via `agentbus history` | Aucune ancienne donnée étrangère |
| SEC-T14 | Lecture via History dans Busmon | Aucune ancienne donnée étrangère |
| SEC-T15 | Ouverture du chat avec `W` | Aucune ancienne conversation |
| SEC-T16 | Consultation des rapports et demandes archivées | Aucune ancienne donnée étrangère |

### B. Suppression et purge

| ID | Test | Résultat attendu |
|---|---|---|
| DEL-T01 | Suppression d’un projet actif | Refus |
| DEL-T02 | Suppression après échec de sauvegarde | Refus |
| DEL-T03 | Suppression sans cible explicite | Refus |
| DEL-T04 | Suppression avec cibles contradictoires | Refus |
| DEL-T05 | Suppression d’un projet voisin | Aucun impact sur les autres projets |
| DEL-T06 | Suppression interrompue | État récupérable et documenté |
| DEL-T07 | Purge avec sauvegarde partagée | Autres projets protégés |
| DEL-T08 | Présence de liens symboliques | Aucun effacement hors périmètre |
| DEL-T09 | Machine distante indisponible | Résultat partiel explicite |
| DEL-T10 | Appel provenant d’un agent | Restrictions existantes maintenues |
| DEL-T11 | Exécution en `--dry-run` | Aucune modification |
| DEL-T12 | Nouvelle exécution après suppression | Comportement idempotent |
| DEL-T13 | Purge d’une ancienne instance homonyme | Nouvelle instance préservée |
| DEL-T14 | Suppression avec `--yes` | Contrôles de sécurité maintenus |
| DEL-T15 | Courses entre vérification et suppression | Aucune suppression d’une nouvelle instance |

### C. CLI et compatibilité

| ID | Test | Résultat attendu |
|---|---|---|
| CLI-T01 | `-p` et `--project` | Comportement identique |
| CLI-T02 | Anciennes syntaxes | Compatibilité documentée |
| CLI-T03 | Collision entre arguments courts | Aucune ambiguïté |
| CLI-T04 | Arguments dans un message libre | Texte préservé |
| CLI-T05 | Sortie JSON | JSON valide |
| CLI-T06 | `--help` | Aide cohérente |
| CLI-T07 | `--version` | Fonctionnement uniforme |
| CLI-T08 | Arguments inconnus | Erreur explicite |
| CLI-T09 | `--host` et `--url` incompatibles | Refus explicite |
| CLI-T10 | Sélection via variable d’environnement | Priorité documentée |
| CLI-T11 | Busmon en lecture seule | Opérations interdites bloquées |
| CLI-T12 | Services existants après migration | Fonctionnement conservé |

Ajoute les tests complémentaires identifiés pendant l’analyse. Utilise impérativement une instance Redis jetable et un endpoint explicitement isolé. Aucun test destructif sur un broker de production. Exécute les suites pertinentes du projet ainsi que les tests de concurrence applicables.

## 11. Découpage proposé des travaux

Ajuste le nombre de PR selon ton analyse en conservant des étapes indépendantes et vérifiables.

### Étape 0 — Analyse et conception

Vérifie le code actuel sur `origin/dev`, lis les décisions et notes pertinentes, inventorie les stockages et les CLI, cartographie les consommateurs et analyse les risques. Propose un contrat d’identité, une stratégie de migration et le découpage des PR.

### Étape 1 — Tests de reproduction

Formalise le défaut constaté par Codex. Ajoute des tests de régression et vérifie qu’ils échouent pour la raison attendue avant correction.

### Étape 2 — Correction P0

Isole les archives, contrôle les lecteurs et rédacteurs, protège la réutilisation des noms et réalise une première validation de sécurité. Cette étape doit pouvoir être livrée indépendamment des améliorations ergonomiques.

### Étape 3 — Identité et migration

Implémente l’identité unique des projets, la migration des données existantes, la gestion multi-hôtes et multi-brokers, les restaurations et la protection contre les anciennes instances.

### Étape 4 — Administration centralisée

Extrais la logique métier commune. Implémente `agentbus reset`, `agentbus delete` et `agentbus purge` avec prévisualisation et résultats structurés.

### Étape 5 — Harmonisation des CLI

Uniformise `-p`, gère les arguments globaux, assure la compatibilité des syntaxes historiques, documente les dépréciations et mets à jour les consommateurs internes.

### Étape 6 — Simplification de Busmon

Utilise la logique métier commune, préserve les fonctionnalités interactives et simplifie les options. Étudie et implémente `--page` et `--readonly` selon le découpage retenu.

### Étape 7 — Documentation et validation finale

Prépare la documentation utilisateur, opérateur et de migration, la matrice de conservation et de suppression des données et les exemples CLI. Exécute les tests de bout en bout et rédige le rapport final de livraison.

## 12. Organisation des reviews

### Désignation de Codex

**Codex doit obligatoirement intervenir comme reviewer indépendant après le codage.** Son identité attendue sur le bus est `codex`.

Vérifie sa présence et sa disponibilité sur le projet Agent-bus approprié. Ne l’affecte pas au développement des fonctionnalités de cette mission.

Utilise les mécanismes officiels du projet pour transmettre les demandes de review, les challenges et les verdicts. Les reviews de Codex doivent porter sur la révision exacte soumise à validation. Maintiens également les autres reviews exigées par les règles du dépôt, notamment `foureyes` pour les modifications risquées.

### Périmètre obligatoire de la review Codex

- Correction effective du défaut initial et isolation des données.
- Suppression et recréation, traitement des archives locales et gestion multi-hôtes.
- Migrations, restaurations, courses concurrentes et suppressions partielles.
- Protections contre les suppressions accidentelles, permissions, ACL et restrictions applicables aux agents.
- Compatibilité des CLI et cohérence de `-p`.
- Effets de bord et risques de perte de données.
- Qualité des tests, pertinence de la documentation et conformité aux objectifs de la mission.

### Informations à transmettre à Codex pour chaque review

```text
Task ID
PR number
Branch
Base commit
Exact head SHA
Worktree path
Changes summary
Security impact
Migration impact
Compatibility impact
Tests executed
Test results
Known limitations
Acceptance criteria covered
```

Codex doit pouvoir effectuer ses propres vérifications et exécuter des tests indépendants dans un environnement isolé.

Toute correction faisant évoluer le HEAD devra faire l’objet d’une nouvelle validation conformément aux règles du projet. Si Codex émet un verdict bloquant, organise la correction puis soumets-lui la nouvelle révision.

Si Codex est indisponible, signale le blocage à la personne. Ne remplace pas silencieusement le reviewer.

## 13. Règles de réalisation et de livraison

- Lis `AGENTS.md` et consulte la mémoire partagée pertinente.
- Utilise des worktrees isolés et préserve les travaux des autres agents.
- Pars de `origin/dev`, cible `dev` et maintiens une PR par étape cohérente.
- Respecte les règles de profondeur des reviews et conserve les preuves de validation liées au HEAD.
- Utilise les procédures officielles de livraison.
- Ne promeus pas vers `main` sans accord de la personne.
- Ne modifie pas les instances de production pour effectuer les tests.
- Ne purge pas les projets existants dans le cadre de cette mission.
- Ne supprime pas les anciennes conversations de l’utilisateur pendant le développement.
- Ne déploie pas de migration destructive sur les données réelles sans validation explicite.
- Respecte l’organisation en fragments du dépôt pour la documentation opérateur.

## 14. Livrables attendus

1. Inventaire des données persistantes.
2. Spécification du cycle de vie des projets.
3. Spécification de l’identité unique.
4. Stratégie de migration.
5. Matrice `reset / delete / purge`.
6. Nouvelle référence des arguments Agentbus.
7. Nouvelle référence des arguments Busmon.
8. Liste des syntaxes dépréciées.
9. Instructions de migration utilisateur.
10. Tests de non-régression.
11. Résultats des tests.
12. Liste des PR et des commits.
13. Verdicts des reviewers, dont Codex.
14. Limitations résiduelles.
15. Rapport de sécurité final.
16. Procédure de récupération ou de retour arrière.

## 15. Définition finale de réussite

- [ ] Un projet supprimé puis recréé avec le même nom ne montre aucune conversation de son prédécesseur.
- [ ] Un redémarrage normal conserve les conversations légitimes.
- [ ] Les projets homonymes sur différents brokers sont isolés.
- [ ] Les anciennes archives ne peuvent pas réactiver une identité supprimée.
- [ ] Agentbus permet de supprimer un projet sans passer par Busmon.
- [ ] Les comportements de `reset`, `delete` et `purge` sont distincts et documentés.
- [ ] Les opérations destructives exigent une cible explicite.
- [ ] Les opérations destructives disposent d’un mode `--dry-run`.
- [ ] Les données des autres projets sont protégées.
- [ ] Le dépôt Git principal est protégé.
- [ ] Les arguments globaux sont harmonisés.
- [ ] `-p` constitue la syntaxe canonique de sélection du projet.
- [ ] Les scripts existants disposent d’une transition compatible.
- [ ] Busmon conserve les fonctionnalités interactives attendues.
- [ ] La logique métier sensible est centralisée.
- [ ] Les migrations ont été testées.
- [ ] Les tests de non-régression passent.
- [ ] Les contrôles de sécurité existants sont préservés.
- [ ] Codex a effectué sa review indépendante.
- [ ] Les reviews obligatoires du projet sont validées sur les HEAD concernés.
- [ ] La documentation est à jour.

### Instruction finale à Master

Tu es autorisé à prendre en charge cette mission, à la découper, à l’organiser et à distribuer les travaux aux agents compétents conformément aux règles du projet.

Commence par la sécurisation du cycle de vie et de la confidentialité des données. Traite la correction P0 indépendamment du chantier ergonomique afin de pouvoir la valider et la livrer rapidement.

Appuie-toi sur les mécanismes existants lorsqu’ils sont adaptés. Justifie les éventuelles divergences architecturales par des éléments techniques vérifiables.

Informe la personne des décisions structurantes, des risques de migration et des arbitrages qui nécessitent son intervention.

**À l’issue du codage de chaque étape concernée, sollicite explicitement Codex pour la review indépendante, avant toute fusion soumise à cette validation.**
