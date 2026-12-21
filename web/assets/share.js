// Page publique d'un lien : copie texte/image et retour visuel après un téléchargement limité.
// Module ES natif : les libellés dynamiques passent par le dictionnaire i18n (FR/EN).
import { applyI18n, initLangSelectors, t } from './i18n.js';

applyI18n();
initLangSelectors();

for (const b of document.querySelectorAll('[data-copy]')) {
  b.addEventListener('click', async () => {
    const text = document.getElementById(b.dataset.copy).textContent;
    try {
      await navigator.clipboard.writeText(text);
      b.textContent = t('Copié');
    } catch {
      b.textContent = t('Copie impossible');
    }
    setTimeout(() => { b.textContent = t('Copier'); }, 2000);
  });
}

for (const form of document.querySelectorAll('form[data-limited]')) {
  form.addEventListener('submit', () => {
    setTimeout(() => {
      form.querySelector('button[type=submit]').disabled = true;
      const note = document.getElementById('dl-note');
      if (note) note.hidden = false;
    }, 0);
  });
}

// Copie directe de l'image en aperçu (liens illimités sans mot de passe).
const copyImg = document.getElementById('btn-copy-img');
if (copyImg && window.ClipboardItem && navigator.clipboard?.write) {
  copyImg.addEventListener('click', async () => {
    const blob = (async () => {
      const res = await fetch(copyImg.dataset.src);
      if (!res.ok) throw new Error();
      const b = await res.blob();
      if (b.type === 'image/png') return b;
      const bmp = await createImageBitmap(b);
      const c = document.createElement('canvas');
      c.width = bmp.width; c.height = bmp.height;
      c.getContext('2d').drawImage(bmp, 0, 0);
      bmp.close();
      return new Promise((ok, ko) => c.toBlob((p) => (p ? ok(p) : ko(new Error())), 'image/png'));
    })();
    blob.catch(() => {});
    try {
      await navigator.clipboard.write([new ClipboardItem({ 'image/png': blob })]);
      copyImg.textContent = t('Image copiée');
    } catch {
      copyImg.textContent = t('Copie impossible');
    }
    setTimeout(() => { copyImg.textContent = t("Copier l'image"); }, 2000);
  });
} else if (copyImg) {
  copyImg.hidden = true;
}
