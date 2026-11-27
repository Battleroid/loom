// /settings: display name (PATCH /api/me) and password
// (POST /api/me/password).
import { api, done } from './lib.js';

function bind(form, send) {
  if (!form) return;
  const status = form.querySelector('[data-status-line]');
  form.addEventListener('submit', async (e) => {
    e.preventDefault();
    const btn = form.querySelector('button[type=submit]');
    btn.disabled = true;
    status.textContent = 'saving…';
    try {
      await send(new FormData(form));
      status.textContent = 'saved';
    } catch (x) {
      status.textContent = x.message;
    } finally {
      btn.disabled = false;
    }
  });
}

bind(document.querySelector('[data-settings-profile]'), async (f) => {
  const res = await api('PATCH', '/api/me', { displayName: String(f.get('displayName') || '') });
  done('Display name saved', res.name);
});

const pw = document.querySelector('[data-settings-password]');
bind(pw, async (f) => {
  await api('POST', '/api/me/password', { current: String(f.get('current') || ''), new: String(f.get('new') || '') });
  pw.reset();
  done('Password changed', 'Your other sessions were signed out.');
});
