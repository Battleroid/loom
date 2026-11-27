// /password: a session with a temporary password picks its own
// (POST /api/me/password), then goes on to where it was headed.
import { api } from './lib.js';

const form = document.querySelector('form[data-form=password-change]');
if (form) {
  const err = form.querySelector('[data-password-err]');
  const text = form.querySelector('[data-password-err-text]');
  form.addEventListener('submit', async (e) => {
    e.preventDefault();
    const btn = form.querySelector('button[type=submit]');
    const f = new FormData(form);
    btn.disabled = true;
    err.hidden = true;
    try {
      await api('POST', '/api/me/password', { current: String(f.get('current') || ''), new: String(f.get('new') || '') });
      const next = form.dataset.next || '/';
      location.assign(next.startsWith('/') && !next.startsWith('//') ? next : '/');
    } catch (x) {
      text.textContent = x.message;
      err.hidden = false;
      btn.disabled = false;
    }
  });
}
