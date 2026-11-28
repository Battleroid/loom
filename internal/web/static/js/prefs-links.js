// /settings, Link cards (_partials/prefs-links.html): the personal default
// layout for newly pasted link cards, GET/PUT /api/me/prefs {"linkShow"}.
// Saved on change; "post" is what a card gets when nothing is set.
import { api } from './lib.js';

const form = document.querySelector('[data-prefs-links-form]');
if (form) {
  const status = form.querySelector('[data-status-line]');
  const radios = [...form.querySelectorAll('input[name=linkShow]')];
  const show = (v) => radios.forEach((r) => { r.checked = r.value === (v || 'post'); });
  api('GET', '/api/me/prefs')
    .then((p) => {
      show(p.linkShow);
      radios.forEach((r) => { r.disabled = false; });
    })
    .catch((x) => { status.textContent = x.message; });
  form.addEventListener('change', async (e) => {
    const r = e.target;
    if (!(r instanceof HTMLInputElement) || r.name !== 'linkShow') return;
    status.textContent = 'saving…';
    try {
      const p = await api('PUT', '/api/me/prefs', { linkShow: r.value });
      show(p.linkShow);
      status.textContent = 'saved';
    } catch (x) {
      status.textContent = x.message;
    }
  });
}
