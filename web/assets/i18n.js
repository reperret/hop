// Internationalisation légère FR/EN (zéro dépendance, ES module natif).
// Le français est la langue source : les clés du dictionnaire sont les chaînes françaises
// exactes (celles du HTML et celles passées à t() dans les modules). L'anglais est appliqué
// à la volée : textes et attributs du HTML via applyI18n(), chaînes dynamiques via t().
// Le choix est persisté dans localStorage (hop.lang) ; sans choix, on suit le navigateur.
//
// Ce module reste importable sous Node (tools/check-i18n.mjs) : aucun accès au DOM,
// à localStorage ou à navigator n'a lieu au chargement sans garde.

const EN = {
  /* ---------- Commun / coquille ---------- */
  'Chargement…': 'Loading…',
  'Hors ligne': 'Offline',
  'Langue': 'Language',
  'Fermer': 'Close',
  'Annuler': 'Cancel',
  'Copier': 'Copy',
  'Copié': 'Copied',
  'Copie impossible': 'Copy failed',
  'Supprimer': 'Delete',
  'Supprimer ?': 'Delete?',
  'Confirmer ?': 'Confirm?',
  'Annuler ?': 'Cancel?',
  'Retirer ?': 'Remove?',
  'Révoquer ?': 'Revoke?',
  'Enregistrer': 'Save',
  'Enregistré': 'Saved',
  'Enregistré ✓': 'Saved ✓',
  'Enregistrement…': 'Saving…',
  'Modification en direct': 'Live editing',
  'Modifier': 'Edit',
  'Partager': 'Share',
  'Partager…': 'Share…',
  'Télécharger': 'Download',
  'Téléchargé': 'Downloaded',
  'Afficher': 'Show',
  'Masquer': 'Hide',
  'Aucun': 'None',
  'Illimité': 'Unlimited',
  'Illimités': 'Unlimited',
  'Sans limite': 'No limit',
  'sans limite': 'no limit',
  'sans expiration': 'no expiry',
  'mot de passe': 'password',
  'Mot de passe': 'Password',
  'Texte': 'Text',
  'Textes': 'Texts',
  'Fichiers': 'Files',
  'Fichier': 'File',
  'Nom': 'Name',
  'Taille': 'Size',
  'Tout': 'All',
  'ou': 'or',
  'Admin': 'Admin',
  'API': 'API',
  'Appareil': 'Device',

  /* ---------- Connexion / inscription ---------- */
  'Transferts rapides de fichiers et textes': 'Fast file and text transfers',
  'E-mail ou identifiant': 'Email or username',
  'Se connecter': 'Sign in',
  'Se connecter avec mon téléphone': 'Sign in with my phone',
  'Nouveau code': 'New code',
  'Prénom': 'First name',
  'NOM': 'LAST NAME',
  'Adresse e-mail': 'Email address',
  "Code d'invitation": 'Invite code',
  'Créer mon compte': 'Create my account',
  'Créer un compte': 'Create an account',
  'Pas encore de compte ?': 'No account yet?',
  'Déjà un compte ?': 'Already have an account?',
  "Créer l'espace": 'Create the space',
  "Créer l'espace administrateur": 'Create the administrator space',
  'Premier démarrage : créez votre espace administrateur.': 'First run: create your administrator space.',
  'Mode démo : inscription libre, conservation 24 h max.': 'Demo mode: open signup, 24 h retention max.',
  '10 caractères minimum': '10 characters minimum',

  /* ---------- Barre du haut / vue principale ---------- */
  'Thème sombre': 'Dark theme',
  'Thème clair': 'Light theme',
  'Mon compte, appareils et paramètres': 'My account, devices and settings',
  'Vues principales': 'Main views',
  'Mon hop': 'My hop',
  'Partages': 'Shares',
  'Les dépôts': 'Drop boxes',
  'Texte à partager': 'Text to share',
  'Écrivez ou collez du texte…': 'Type or paste text…',
  'Écrivez ou collez…': 'Type or paste…',
  'Écrivez, collez ou déposez un fichier…': 'Type, paste or drop a file…',
  'Ajouter': 'Add',
  'Joindre des fichiers': 'Attach files',
  'Envoyer un dossier entier (zippé automatiquement)': 'Send an entire folder (zipped automatically)',
  'Joindre un dossier': 'Attach a folder',
  'Dossier': 'Folder',
  'Coller le presse-papier': 'Paste the clipboard',
  'Coller': 'Paste',
  'Durée de conservation': 'Retention period',
  '1 heure': '1 hour',
  '1 jour': '1 day',
  '3 jours': '3 days',
  '7 jours': '7 days',
  '14 jours': '14 days',
  '30 jours': '30 days',
  '90 jours': '90 days',
  'Supprimé après 1 téléchargement ou 1 lecture': 'Deleted after 1 download or 1 read',
  'Usage unique': 'One-time',
  'Envoyer': 'Send',
  'Rechercher…': 'Search…',
  'Rechercher dans les éléments': 'Search items',
  'Trier par': 'Sort by',
  'Récents': 'Recent',
  'Expiration': 'Expiry',
  'Sélectionner': 'Select',
  'Terminer': 'Done',
  'Tout sélectionner': 'Select all',
  'Tout désélectionner': 'Deselect all',
  'Annuler la sélection': 'Cancel selection',
  'Créer un lot': 'Create a batch',
  'Épinglés': 'Pinned',
  "Rien pour l'instant": 'Nothing here yet',
  'Connecter un téléphone': 'Connect a phone',
  'Tout télécharger': 'Download all',
  "Supprime tous les fichiers et textes de l'espace": 'Deletes all files and texts from the space',
  "Vider l'espace": 'Clear space',
  'Déposez pour partager': 'Drop to share',

  /* ---------- Vue Partages ---------- */
  'Mes partages actifs': 'My active shares',
  'Nouveau lot': 'New batch',
  'Lots': 'Batches',
  'Liens simples': 'Simple links',
  'Aucun partage actif': 'No active shares',
  'Partagez un fichier ou sélectionnez plusieurs éléments dans « Mon hop » pour créer un lot.':
    'Share a file or select several items in "My hop" to create a batch.',
  'Tout supprimer': 'Delete all',

  /* ---------- Vue Dépôts ---------- */
  'Mes boîtes de dépôt': 'My drop boxes',
  'Nouveau dépôt': 'New drop box',
  'Nom de la boîte': 'Box name',
  'Ex. Photos, Factures…': 'E.g. Photos, Invoices…',
  'Validité': 'Validity',
  'Capacité max': 'Max capacity',
  '50 Mo': '50 MB',
  '200 Mo': '200 MB',
  '500 Mo': '500 MB',
  '1 Go': '1 GB',
  'Mot de passe (facultatif)': 'Password (optional)',
  "M'avertir par mail à chaque dépôt": 'Email me on each deposit',
  'Lien de dépôt': 'Drop link',
  'Afficher le QR code': 'Show QR code',
  'Masquer le QR code': 'Hide QR code',
  'Aucune boîte de dépôt active.': 'No active drop box.',
  'Créer la boîte': 'Create the box',
  'Éléments reçus': 'Received items',
  'Aucun élément reçu dans cette boîte.': 'No item received in this box.',
  'Anonyme': 'Anonymous',
  'Copier le lien de dépôt': 'Copy the drop link',
  'Supprimer cette boîte de dépôt': 'Delete this drop box',
  'Boîte supprimée': 'Box deleted',
  'Boîte de dépôt': 'Drop box',

  /* ---------- Dialogues ---------- */
  'Mon compte': 'My account',
  'Sections du compte': 'Account sections',
  'Compte': 'Account',
  'Appareils': 'Devices',
  'Invitations': 'Invites',
  'À propos': 'About',
  'Déconnexion': 'Sign out',
  'Changer la photo': 'Change photo',
  'Retirer': 'Remove',
  'Enregistrer le profil': 'Save profile',
  'Mot de passe actuel': 'Current password',
  'Nouveau mot de passe': 'New password',
  'Changer le mot de passe': 'Change password',
  'Supprimer mon compte': 'Delete my account',
  'Supprime définitivement tous vos fichiers, textes et liens.': 'Permanently deletes all your files, texts and links.',
  'Confirmez avec votre mot de passe': 'Confirm with your password',
  'Supprimer définitivement': 'Delete permanently',
  'Copier le lien': 'Copy link',
  "Inviter quelqu'un": 'Invite someone',
  "Lien d'invitation": 'Invite link',
  "Copier l'invitation": 'Copy invite',
  "Jetons d'API": 'API tokens',
  'Documentation API ↗': 'API Docs ↗',
  'Créer un jeton': 'Create token',
  "Jeton d'API": 'API token',
  'Copier le jeton': 'Copy token',
  'Copier un exemple': 'Copy an example',
  'Affiché une seule fois.': 'Shown only once.',
  'Utilisateurs': 'Users',
  'Stockage hop': 'hop storage',
  'Éléments': 'Items',
  'Liens actifs': 'Active links',
  'Boîtes de dépôt': 'Drop boxes',
  'Mails (24 h)': 'Emails (24 h)',
  'actives': 'active',
  'Inviter': 'Invite',
  'Notes, transferts rapides et boîtes de dépôt collaboratives entre vos appareils.':
    'Notes, quick transfers and collaborative drop boxes between your devices.',
  'Licence MIT': 'MIT License',
  'Texte à lecture limitée': 'Limited-read text',
  'Lien de partage': 'Share link',
  'Historique': 'History',
  'Nom du lot (facultatif)': 'Batch name (optional)',
  'Ex. Photos vacances, Dossier client…': 'E.g. Holiday photos, Client folder…',
  'Téléchargements': 'Downloads',
  'Un seul': 'One only',
  '3 au maximum': '3 max',
  '10 au maximum': '10 max',
  'Générer un code à 6 chiffres': 'Generate a 6-digit code',
  'Générer': 'Generate',
  'Appliquer': 'Apply',
  'Retirer le mot de passe actuel': 'Remove current password',
  'Envoyer par mail (facultatif)': 'Send by email (optional)',
  "M'avertir par mail au téléchargement": 'Email me on download',
  'Créer le lien': 'Create link',
  'Créer le lot': 'Create the batch',
  'Envoyer par mail': 'Send by email',
  'Supprimer le lien': 'Delete link',
  'Connecter un appareil': 'Connect a device',
  'Autoriser cet appareil à accéder à votre espace': 'Allow this device to access your space',
  'Refuser': 'Decline',
  'Autoriser': 'Allow',
  'Dézoomer': 'Zoom out',
  'Réinitialiser le zoom': 'Reset zoom',
  'Zoomer': 'Zoom in',

  /* ---------- Page publique d'un lien (share.html) ---------- */
  'Texte partagé': 'Shared text',
  'Tout télécharger (.zip)': 'Download all (.zip)',
  "Ce lien ne fonctionne qu'une fois : enregistrez bien l'archive.":
    'This link works only once: be sure to save the archive.',
  "Ce lien ne fonctionne qu'une fois : enregistrez bien le fichier.":
    'This link works only once: be sure to save the file.',
  "Téléchargement lancé. Ce lien ne servira plus : gardez bien l'archive.":
    'Download started. This link will not serve again: keep the archive safe.',
  "Téléchargement lancé. Ce lien ne servira plus : gardez bien le fichier.":
    'Download started. This link will not serve again: keep the file safe.',
  'Téléchargement lancé. Rechargez la page pour en faire un autre.':
    'Download started. Reload the page to make another one.',
  'Saisissez le mot de passe reçu pour afficher le texte.':
    'Enter the password you received to display the text.',
  "Le texte s'affiche à la demande et ce lien ne le montrera qu'un nombre limité de fois.":
    'The text is shown on demand and this link will only display it a limited number of times.',
  'Afficher le texte': 'Show the text',
  "Copier l'image": 'Copy image',
  'Partagé avec hop': 'Shared with hop',
  'Lien introuvable': 'Link not found',
  'Lien expiré': 'Link expired',
  'Lien déjà utilisé': 'Link already used',
  "Ce lien n'existe pas ou a été retiré par la personne qui l'a partagé.":
    "This link does not exist or was removed by the person who shared it.",
  "Ce lien n'est plus valable.": 'This link is no longer valid.',
  'Ce lien permettait un nombre limité de téléchargements : ils ont tous été faits.':
    'This link allowed a limited number of downloads: they have all been used.',
  'Trop d\'essais. Réessayez dans quelques minutes.': 'Too many attempts. Try again in a few minutes.',
  'Mot de passe incorrect.': 'Incorrect password.',
  'Lien à usage unique': 'One-time link',

  /* ---------- Page publique d'un dépôt (drop.html) ---------- */
  'Cette boîte de dépôt n\'existe pas ou a été fermée.': 'This drop box does not exist or has been closed.',
  "Cette boîte de dépôt n'est plus ouverte.": 'This drop box is no longer open.',
  'Votre nom ou pseudo': 'Your name or nickname',
  'Commentaire (facultatif)': 'Comment (optional)',
  'Type de contenu': 'Content type',
  'Glissez vos fichiers ici ou sélectionnez-les': 'Drag your files here or select them',
  'Choisir des fichiers': 'Choose files',
  'Collez ou écrivez le texte à transmettre…': 'Paste or write the text to send…',
  'Envoyer le texte': 'Send the text',
  'Texte à déposer': 'Text to deposit',
  'Espace collaboratif : toute personne avec ce lien peut voir, télécharger et supprimer les éléments déposés.':
    'Collaborative space: anyone with this link can view, download and delete the deposited items.',

  /* ---------- Documentation API (api.html) ---------- */
  "Retour à l'app": 'Back to the app',
  'Piloter hop par API': 'Drive hop with the API',
  'Déposez des fichiers, partagez des liens courts, créez des boîtes de dépôt et gérez vos notes depuis un script, un CI ou un terminal.':
    'Upload files, share short links, create drop boxes and manage your notes from a script, a CI or a terminal.',
  'Authentification': 'Authentication',
  'Créez un jeton dans votre espace (': 'Create a token in your space (',
  'menu espace › Avancé › API': 'space menu › Advanced › API',
  "), puis envoyez-le dans l'en-tête ": '), then send it in the ',
  'En-tête ': 'Header ',
  ' :': ':',
  "Un jeton ouvre tout le contenu de son espace (fichiers, textes, liens, lots, boîtes de dépôt) mais jamais les appareils, invitations, autres jetons ni l'administration.":
    "A token opens all the content of its space (files, texts, links, batches, drop boxes) but never devices, invites, other tokens or administration.",
  'Envoyer un fichier en une commande': 'Send a file in one command',
  ' — corps brut (jusqu\'à 4 Go, ': ' — raw body (up to 4 GB, ',
  ' requis).': ' required).',
  'Paramètre': 'Parameter',
  'Valeurs': 'Values',
  'Effet': 'Effect',
  'Durée de conservation (défaut ': 'Retention period (default ',
  ')': ')',
  'Lectures max depuis l\'espace (': 'Max reads from the space (',
  ' = usage unique)': ' = one-time)',
  'Crée un lien public court et le renvoie dans ': 'Creates a short public link and returns it in ',
  'Envoie un lien individuel par mail (admin uniquement)': 'Sends an individual link by email (admin only)',
  'Validité et limite de téléchargements du lien créé': 'Validity and download limit of the created link',
  'idem': 'same',
  'Textes & éléments': 'Texts & items',
  'Méthode & route': 'Method & route',
  'Rôle': 'Role',
  'Espace, occupation, quota, tailles max': 'Space, usage, quota, max sizes',
  'Liste de tous les éléments (y compris ': 'List of all items (including ',
  ' et dépôts reçus)': ' and received deposits)',
  'Télécharger un fichier (supporte ': 'Download a file (supports ',
  ' et ': ' and ',
  'Lire un texte à lecture limitée': 'Read a limited-read text',
  ' — épingler, renommer ou éditer': ' — pin, rename or edit',
  'Supprimer un élément': 'Delete an item',
  ' — suppression multiple': ' — bulk delete',
  'Archive ': 'Archive ',
  ' de tous les fichiers ou d\'une sélection': ' of all files or a selection',
  'Liens publics & lots multi-fichiers': 'Public links & multi-file batches',
  'Lister les liens actifs d\'un élément': 'List the active links of an item',
  'Créer un lien (ou envoyer par mail avec ': 'Create a link (or send by email with ',
  '))': '))',
  'Modifier validité, limite, mot de passe ou accusé sans changer l\'URL':
    'Modify validity, limit, password or receipt without changing the URL',
  'QR code SVG d\'un lien existant': 'SVG QR code of an existing link',
  'Créer / lister les liens de lots multi-fichiers': 'Create / list multi-file batch links',
  'Révoquer un lien ou un lot': 'Revoke a link or a batch',
  'Boîtes de dépôt (': 'Drop boxes (',
  'Créez par script un lien public sur lequel un tiers peut déposer des fichiers directement dans votre espace.':
    'Create by script a public link on which a third party can drop files directly into your space.',
  'Créer une boîte (renvoie ': 'Create a box (returns ',
  'Lister les boîtes actives et leur occupation réelle': 'List active boxes and their real usage',
  'Fermer une boîte de dépôt': 'Close a drop box',
  'Envoi par morceaux (gros fichiers reprenables)': 'Chunked upload (large resumable files)',
  ' → ': ' → ',
  'Morceaux déjà reçus (reprise)': 'Chunks already received (resume)',
  'Envoyer le morceau ': 'Send chunk ',
  ' (corps brut, 8 Mo max)': ' (raw body, 8 MB max)',
  'Finaliser l\'envoi': 'Complete the upload',

  /* ---------- Chaînes dynamiques (t) ---------- */
  'Session expirée, reconnectez-vous.': 'Session expired, please sign in again.',
  'Connexion impossible. Vérifiez le réseau.': 'Connection failed. Check the network.',
  'Erreur {status}': 'Error {status}',
  'Cet appareil a été déconnecté.': 'This device has been disconnected.',
  "Ce lien d'appairage a expiré ou a déjà servi.": 'This pairing link has expired or has already been used.',
  'Cet appareil est connecté à l’espace « {space} ».': 'This device is connected to the space "{space}".',
  'Connecté à l\'espace « {space} ».': 'Connected to the space "{space}".',
  'Code expiré.': 'Code expired.',
  'Scannez avec un appareil connecté · {min} min {sec} s': 'Scan with a connected device · {min} min {sec} s',
  'Valable {min} min {sec} s': 'Valid for {min} min {sec} s',
  'Téléphone connecté': 'Phone connected',
  'Appareil connecté': 'Device connected',
  'Appareil déconnecté.': 'Device disconnected.',
  'Ajouté le {date}': 'Added on {date}',
  'Ouvrir {name}': 'Open {name}',
  'Télécharger {name}': 'Download {name}',
  'Sélectionner {name}': 'Select {name}',
  'Supprimer {name}': 'Delete {name}',
  'Plus d\'actions pour {name}': 'More actions for {name}',
  'Partager {name} par lien': 'Share {name} by link',
  'Lien actif ({name}) — cliquer pour copier ou régler': 'Active link ({name}) — click to copy or adjust',
  'Lien de partage (actif)': 'Share link (active)',
  'Partager par lien': 'Share by link',
  'ce texte': 'this text',
  'Texte masqué': 'Hidden text',
  'Lire': 'Read',
  'Lire le texte': 'Read the text',
  'Lire (dernière lecture)': 'Read (last read)',
  'Dernière lecture : copiez-le avant de fermer.': 'Last read: copy it before closing.',
  'Afficher tout': 'Show all',
  'Réduire': 'Collapse',
  'Copier le texte': 'Copy the text',
  "Copier l'image": 'Copy image',
  'Copier le contenu': 'Copy the content',
  'car.': 'chars',
  'lecture unique': 'single read',
  'téléchargement unique': 'single download',
  '{n} lectures restantes': '{n} reads left',
  '{n} lecture restante': '{n} read left',
  '{n} téléchargements restants': '{n} downloads left',
  '{n} téléchargement restant': '{n} download left',
  'Épingler': 'Pin',
  'Désépingler': 'Unpin',
  'Renommer': 'Rename',
  'Renommer le fichier': 'Rename the file',
  'Modifier le texte': 'Edit the text',
  'Nom du fichier': 'File name',
  'Titre (facultatif)': 'Title (optional)',
  'Le nom du fichier ne peut pas être vide.': 'The file name cannot be empty.',
  'Partage reçu': 'Share received',
  'Texte envoyé': 'Text sent',
  'Envoi annulé': 'Send cancelled',
  'Annuler l\'envoi': 'Undo',
  'en usage unique': 'one-time',
  'limité à {n} téléchargements': 'limited to {n} downloads',
  'Le presse-papier est vide.': 'The clipboard is empty.',
  'Accès au presse-papier refusé : collez dans la zone de texte.': 'Clipboard access denied: paste into the text area.',
  '{name} est vide.': '{name} is empty.',
  '{name} dépasse {size}.': '{name} exceeds {size}.',
  'Fichier envoyé': 'File sent',
  '{n} fichiers envoyés': '{n} files sent',
  'En attente': 'Pending',
  'Préparation…': 'Preparing…',
  'Réessayer': 'Retry',
  "Annuler l'envoi de {name}": 'Cancel sending {name}',
  'Annulé': 'Cancelled',
  'Réseau indisponible': 'Network unavailable',
  'Connexion perdue, nouvel essai…': 'Connection lost, retrying…',
  'Connexion perdue.': 'Connection lost.',
  "Échec de l'envoi": 'Send failed',
  'Téléchargement…': 'Downloading…',
  'Fermer {name}': 'Close {name}',
  'Confié au navigateur': 'Handed to the browser',
  'App Fichiers › Téléchargements.': 'Files app › Downloads.',
  'Dossier Téléchargements (⌥⌘L dans le navigateur).': 'Downloads folder (⌥⌘L in the browser).',
  'Dossier Téléchargements (Ctrl+J dans le navigateur).': 'Downloads folder (Ctrl+J in the browser).',
  '{pct} % de {size}': '{pct} % of {size}',
  '{used} sur {max}': '{used} of {max}',
  'Mot de passe :': 'Password:',
  'Image copiée': 'Image copied',
  'Prêt': 'Ready',
  'Enregistrer…': 'Save…',
  '« Enregistrer… » puis « Enregistrer dans Fichiers ».': '"Save…" then "Save to Files".',
  'Copie impossible : téléchargez le fichier.': 'Copy failed: download the file.',
  'Compression de « {name} »…': 'Compressing "{name}"…',
  '{n} fichier à téléchargement limité non inclus.': '{n} limited-download file not included.',
  '{n} fichiers à téléchargement limité non inclus.': '{n} limited-download files not included.',
  'Éléments supprimés': 'Items deleted',
  'Supprimer ({n}) ?': 'Delete ({n})?',
  'Tout supprimer ?': 'Delete everything?',
  'Espace vidé': 'Space cleared',
  'Ajoutez au moins 2 éléments dans « Mon hop » pour créer un lot':
    'Add at least 2 items in "My hop" to create a batch',
  'Sélectionnez au moins 2 éléments puis cliquez sur « Créer un lot »':
    'Select at least 2 items then click "Create a batch"',
  'Lot de {n} éléments': 'Batch of {n} items',
  'Lot de {n} élément': 'Batch of {n} item',
  'Mot de passe : 6 caractères minimum.': 'Password: 6 characters minimum.',
  'Inchangé (saisir pour modifier)': 'Unchanged (type to modify)',
  '{n} tél. max': '{n} dl. max',
  '{done}/{max} tél.': '{done}/{max} dl.',
  '{n} téléchargement': '{n} download',
  '{n} téléchargements': '{n} downloads',
  'Aucun téléchargement pour l’instant.': 'No download yet.',
  'Envoyé à {emails}': 'Sent to {emails}',
  'Non envoyé à {email} : {message}': 'Not sent to {email}: {message}',
  'Envoi…': 'Sending…',
  'Création…': 'Creating…',
  'Lien créé': 'Link created',
  'Lien supprimé': 'Link deleted',
  'Lot supprimé (fichiers conservés)': 'Batch deleted (files kept)',
  'Réglages enregistrés': 'Settings saved',
  'QR code copié dans le presse-papier': 'QR code copied to the clipboard',
  'QR code téléchargé en PNG': 'QR code downloaded as PNG',
  'Conversion QR impossible': 'QR conversion failed',
  'Export PNG impossible': 'PNG export failed',
  'Modifier ou afficher le QR code': 'Edit or show the QR code',
  'Supprimer le lot (conserve les fichiers)': 'Delete the batch (keeps the files)',
  'Réglages du lien': 'Link settings',
  'Note texte': 'Text note',
  'Contenu ({n})': 'Contents ({n})',
  'Lots ({n})': 'Batches ({n})',
  'Liens simples ({n})': 'Simple links ({n})',
  'Supprimer ce lot ?': 'Delete this batch?',
  'Supprimer les {n} lots ?': 'Delete the {n} batches?',
  'Supprimer ce lien ?': 'Delete this link?',
  'Supprimer les {n} liens ?': 'Delete the {n} links?',
  'Tous les lots supprimés (fichiers conservés)': 'All batches deleted (files kept)',
  'Tous les liens simples supprimés (fichiers conservés)': 'All simple links deleted (files kept)',
  'envoyé à {email}': 'sent to {email}',
  'Lien copié': 'Link copied',
  'Dépôt': 'Drop',
  '{left} disponibles sur {max}': '{left} available of {max}',
  'Élément supprimé.': 'Item deleted.',
  'Texte déposé.': 'Text deposited.',
  '{name} déposé.': '{name} deposited.',
  'Ouvrir en taille réelle': 'Open full size',
  'Ouvrir': 'Open',
  'Image': 'Image',
  'élément': 'item',
  'éléments': 'items',
  '{n} élément': '{n} item',
  '{n} éléments': '{n} items',
  'Aperçu non disponible pour ce format.': 'Preview not available for this format.',
  'Impossible d\'afficher l\'image.': 'Cannot display the image.',
  'Impossible d\'afficher le PDF.': 'Cannot display the PDF.',
  'Lecture vidéo impossible dans ce navigateur.': 'Video playback impossible in this browser.',
  'Impossible de lire le fichier texte.': 'Cannot read the text file.',
  '{n} pages': '{n} pages',
  'Afficher les pages suivantes': 'Show next pages',
  'Minimum 10 Mo.': 'Minimum 10 MB.',
  'Nouveau quota en Mo pour « {name} » :': 'New quota in MB for "{name}":',
  'Quota mis à jour': 'Quota updated',
  'Quota': 'Quota',
  'Mdp': 'Pwd',
  'Réinitialiser le mot de passe': 'Reset the password',
  'Nouveau mot de passe (10 caractères min.) pour « {name} » :': 'New password (10 chars min.) for "{name}":',
  'Mot de passe réinitialisé': 'Password reset',
  'Supprimer l\'espace {name}': 'Delete the space {name}',
  'Espace « {name} » supprimé': 'Space "{name}" deleted',
  'Vous': 'You',
  'actif {ago}': 'active {ago}',
  'jamais connecté': 'never connected',
  'créé le {date}': 'created on {date}',
  '{n} actif (7 j)': '{n} active (7 d)',
  '{n} actifs (7 j)': '{n} active (7 d)',
  '{size} libre': '{size} free',
  'disque —': 'disk —',
  'en ligne < 1 min': 'up < 1 min',
  'uptime {n} min': 'uptime {n} min',
  'uptime {n} h': 'uptime {n} h',
  'uptime {n} j': 'uptime {n} d',
  'Cet appareil · ': 'This device · ',
  'ajouté le {date} · actif {ago}': 'added on {date} · active {ago}',
  'Retirer {name}': 'Remove {name}',
  'Invitation …{hint}': 'Invite …{hint}',
  'utilisée {ago} par « {name} »': 'used {ago} by "{name}"',
  'créée le {date}': 'created on {date}',
  'créée {ago} · {left}': 'created {ago} · {left}',
  'Utilisée': 'Used',
  'Expirée': 'Expired',
  'Annuler cette invitation': 'Cancel this invite',
  'Invitation copiée': 'Invite copied',
  'Invitation hop': 'hop invite',
  'Jeton …{hint}': 'Token …{hint}',
  'créé le {date} · utilisé {ago}': 'created on {date} · used {ago}',
  'créé le {date} · jamais utilisé': 'created on {date} · never used',
  'Révoquer ce jeton': 'Revoke this token',
  'Jeton copié': 'Token copied',
  'Photo mise à jour': 'Photo updated',
  'Photo retirée': 'Photo removed',
  'Profil enregistré': 'Profile saved',
  'Mot de passe modifié': 'Password changed',
  'Espace supprimé.': 'Space deleted.',
  "Je t'invite sur hop, un espace rapide de notes et transferts entre appareils. Crée ton espace avec ce lien (valable 7 jours, une seule fois) :":
    'I invite you to hop, a quick space for notes and transfers between devices. Create your space with this link (valid 7 days, single use):',
  'Sélectionnez au moins 2 éléments': 'Select at least 2 items',

  /* ---------- Erreurs API, traduites par leur code (repli : message serveur) ---------- */
  'error.server': 'Server error.',
  'error.unauthorized': 'Session expired, please sign in again.',
  'error.bad_credentials': 'Incorrect identifier or password.',
  'error.bad_password': 'Incorrect password.',
  'error.weak_password': 'Password: 10 to 72 characters.',
  'error.bad_email': 'Invalid email address.',
  'error.email_taken': 'This email address is already in use.',
  'error.taken': 'This account already exists.',
  'error.bad_name': 'First and last name required.',
  'error.bad_space': 'Space name: 3 to 32 characters, lowercase, digits or dashes.',
  'error.bad_invite': 'Incorrect, expired or already used invite code.',
  'error.closed': 'Account creation is closed.',
  'error.forbidden': 'Request refused.',
  'error.not_found': 'Not found.',
  'error.gone': 'Gone.',
  'error.expired': 'Expired code.',
  'error.used': 'Already used the expected number of times.',
  'error.too_many': 'Too many attempts. Try again in a few minutes.',
  'error.too_large': 'Too large.',
  'error.quota': 'Space full: delete items.',
  'error.disk_full': 'The server is out of space for this file.',
  'error.drop_full': 'Capacity of this drop box exceeded.',
  'error.empty': 'Empty content.',
  'error.bad_ttl': 'Unknown retention period.',
  'error.bad_reads': 'Download limit: 0 (unlimited) to 100.',
  'error.bad_ids': 'Invalid selection.',
  'error.bad_items': 'Select between 2 and 200 items.',
  'error.bad_kind': 'Invalid kind parameter.',
  'error.bad_json': 'Unreadable request.',
  'error.encryption_removed': 'End-to-end encryption was removed: send content in clear text.',
  'error.bad_chunk': 'Unexpected chunk.',
  'error.incomplete': 'Incomplete file: send it again.',
  'error.bad_image': 'Accepted formats: PNG, JPEG or WebP.',
  'error.bad_token': 'Invalid or revoked API token.',
  'error.token_refused': 'An API token does not open this function.',
  'error.bad_quota': 'Quota: between 10 MB and 100 GB.',
  'error.bad_pin': 'An item with limited reads cannot be pinned.',
  'error.not_editable': 'This item cannot be edited.',
  'error.self_delete': 'Cannot delete your own administrator space.',
  'error.mail_off': 'Email sending is not enabled for this space.',
  'error.length_required': 'Content-Length header required.',
};

// Chaînes dynamiques rendues côté serveur (notes, quotas, tailles) : traduites par motif,
// uniquement dans les conteneurs listés dans PATTERN_ROOTS (jamais dans le contenu
// utilisateur : textes partagés, noms de fichiers).
const FR_MONTHS = { 'janv.': 'Jan', 'févr.': 'Feb', 'mars': 'Mar', 'avr.': 'Apr', 'mai': 'May', 'juin': 'Jun', 'juil.': 'Jul', 'août': 'Aug', 'sept.': 'Sep', 'oct.': 'Oct', 'nov.': 'Nov', 'déc.': 'Dec' };

function frDateEn(s) {
  return s
    .replace(/\b(janv\.|févr\.|mars|avr\.|mai|juin|juil\.|août|sept\.|oct\.|nov\.|déc\.)\b/g, (m) => FR_MONTHS[m] || m)
    .replace(/ à /g, ' at ');
}

const EN_PATTERNS = [
  [/^Disponible jusqu'au (.+)$/, (m) => `Available until ${frDateEn(m[1])}`],
  [/^Ouvert jusqu'au (.+)$/, (m) => `Open until ${frDateEn(m[1])}`],
  [/^Encore (\d+) téléchargements possibles$/, (m) => `${m[1]} downloads left`],
  [/^Encore (\d+) téléchargement possible$/, (m) => `${m[1]} download left`],
  [/^Encore (\d+) lectures possibles$/, (m) => `${m[1]} reads left`],
  [/^Encore (\d+) lecture possible$/, (m) => `${m[1]} read left`],
  [/^C'était la dernière lecture : ce lien ne fonctionne plus\.$/, () => 'That was the last read: this link no longer works.'],
  [/^C'était la dernière fois : ce lien ne fonctionne plus\.$/, () => 'That was the last time: this link no longer works.'],
  [/^(\d+) éléments partagés$/, (m) => `${m[1]} shared items`],
  [/^(\d+(?:[,.]\d+)?) (o|Ko|Mo|Go|To)$/, (m) => {
    const units = { o: 'B', Ko: 'KB', Mo: 'MB', Go: 'GB', To: 'TB' };
    return `${m[1].replace(',', '.')} ${units[m[2]] || m[2]}`;
  }],
  [/^(.+) disponibles sur (.+)$/, (m) => `${sizeEn(m[1])} available of ${sizeEn(m[2])}`],
];

function sizeEn(s) {
  const m = /^(\d+(?:[,.]\d+)?) (o|Ko|Mo|Go|To)$/.exec(s);
  if (!m) return s;
  const units = { o: 'B', Ko: 'KB', Mo: 'MB', Go: 'GB', To: 'TB' };
  return `${m[1].replace(',', '.')} ${units[m[2]] || m[2]}`;
}

// Conteneurs où les motifs s'appliquent (chaînes générées par le serveur).
// Exporté pour tools/check-i18n.mjs qui vérifie sa propre liste de zones synchronisée.
export const PATTERN_ROOTS = '.share-meta span, .drop-subtitle span, #drop-quota-text, .share-card h1, .batch-size, .share-muted';

let current = (() => {
  try {
    const saved = localStorage.getItem('hop.lang');
    if (saved === 'en' || saved === 'fr') return saved;
  } catch { /* Node ou navigation privée */ }
  const nav = typeof navigator !== 'undefined' ? navigator.language || '' : '';
  return nav.toLowerCase().startsWith('fr') ? 'fr' : (nav ? 'en' : 'fr');
})();

export const lang = () => current;

export function setLang(l) {
  current = l === 'en' ? 'en' : 'fr';
  try { localStorage.setItem('hop.lang', current); } catch { /* navigation privée */ }
  location.reload();
}

function interpolate(s, vars) {
  if (!vars) return s;
  return s.replace(/\{(\w+)\}/g, (m, k) => (vars[k] !== undefined ? String(vars[k]) : m));
}

// Traduit une chaîne française (clé du dictionnaire) ; {vars} sont interpolés dans les deux langues.
export function t(fr, vars) {
  const src = current === 'en' ? (EN[fr] !== undefined ? EN[fr] : fr) : fr;
  return interpolate(src, vars);
}

// Message d'erreur API : traduction par code si connue, sinon repli sur le message serveur.
export function tError(code, fallback) {
  if (current === 'en' && code && EN[`error.${code}`]) return EN[`error.${code}`];
  return fallback;
}

// Dictionnaire exposé pour tools/check-i18n.mjs (vérification de couverture EN/FR).
export const dictionary = EN;
export const patterns = EN_PATTERNS;

const SKIP_TAGS = new Set(['SCRIPT', 'STYLE', 'PRE', 'CODE', 'TEXTAREA', 'SVG', 'NOSCRIPT']);
const ATTRS = ['placeholder', 'title', 'aria-label', 'alt'];

// Candidats de recherche pour un nœud texte brut : la forme trimmée d'abord (cas courant),
// puis la forme « espaces collapsés » qui conserve les espaces de bord — nécessaire pour les
// clés-fragments du dictionnaire (ex. « ), puis envoyez-le dans l'en-tête » avec espace final).
function lookupCandidates(raw) {
  const norm = String(raw).replace(/\u00a0/g, ' ').replace(/\s+/g, ' ');
  const trimmed = norm.trim();
  return trimmed === norm ? [norm] : [trimmed, norm];
}

// Traduit une chaîne brute ; retourne la chaîne anglaise ou null si inconnue.
// Exposé pour tools/check-i18n.mjs qui doit rejouer exactement la même recherche.
export function lookupEn(raw, withPatterns = false) {
  for (const key of lookupCandidates(raw)) {
    if (EN[key] !== undefined) return EN[key];
  }
  if (withPatterns) {
    const key = lookupCandidates(raw)[0];
    for (const [re, fn] of EN_PATTERNS) {
      const m = re.exec(key);
      if (m) return fn(m);
    }
  }
  return null;
}

// Traduit les nœuds texte et attributs présents dans le HTML quand lang === 'en'.
// Les motifs (chaînes dynamiques du serveur) ne s'appliquent que dans PATTERN_ROOTS.
export function applyI18n(root) {
  if (typeof document === 'undefined') return;
  const scope = root || document.body;
  document.documentElement.lang = current;
  if (current !== 'en') return;
  // Titre de l'onglet : chaque segment séparé par « · » est traduit s'il est connu
  // (les noms de fichiers et contenus utilisateur n'y figurent pas dans le dictionnaire).
  if (document.title) {
    document.title = document.title.split(' · ')
      .map((seg) => lookupEn(seg) ?? seg)
      .join(' · ');
  }
  const patternZones = [...scope.querySelectorAll(PATTERN_ROOTS)];
  const inPatternZone = (node) => patternZones.some((z) => z === node || z.contains(node));
  const walker = document.createTreeWalker(scope, NodeFilter.SHOW_TEXT);
  let n;
  while ((n = walker.nextNode())) {
    if (SKIP_TAGS.has(n.parentElement?.tagName)) continue;
    const raw = n.nodeValue;
    if (!raw.trim()) continue;
    const out = lookupEn(raw, inPatternZone(n.parentElement));
    if (out !== null) n.nodeValue = raw.replace(raw.trim(), out);
  }
  for (const el of scope.querySelectorAll(ATTRS.map((a) => `[${a}]`).join(','))) {
    for (const a of ATTRS) {
      const v = el.getAttribute(a);
      if (!v) continue;
      const out = lookupEn(v, inPatternZone(el));
      if (out !== null) el.setAttribute(a, out);
    }
  }
}

// Sélecteurs de langue [data-lang-select] : valeur courante + persistance au changement.
export function initLangSelectors() {
  if (typeof document === 'undefined') return;
  for (const sel of document.querySelectorAll('[data-lang-select]')) {
    sel.value = current;
    sel.addEventListener('change', () => setLang(sel.value));
  }
}
