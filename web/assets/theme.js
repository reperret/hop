// Thème choisi sur cet appareil, appliqué AVANT l'affichage (script synchrone dans <head>) pour
// éviter un éclair de clair avant le sombre. Fichier séparé : la CSP interdit le script en ligne.
// Clair par défaut, quel que soit le réglage du système (cf. app.css).
(function () {
  var dark = false;
  try { dark = localStorage.getItem('fc.theme') === 'dark'; } catch (e) { /* navigation privée */ }
  document.documentElement.dataset.theme = dark ? 'dark' : 'light';
})();
