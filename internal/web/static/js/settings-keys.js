// /settings, API keys (_partials/settings-keys.html, kit ApiTokens): lists
// GET /api/me/keys, makes keys with POST /api/me/keys {"name","scopes","expiresIn"}
// and shows the new token once, revokes with DELETE /api/me/keys/{id} after a
// danger confirm. Rows are built with DOM calls; key names are user text.
import { pbConfirm, pbInit } from '/static/vendor/patchbay/patchbay.mjs';
import { api, done, fail, h, when } from './lib.js';

const root = document.querySelector('[data-keys]');
if (root) {
  const body = root.querySelector('[data-keys-body]');
  const table = root.querySelector('[data-keys-table]');
  const empty = root.querySelector('[data-keys-empty]');
  const status = root.querySelector('[data-keys-status]');
  const once = root.querySelector('[data-keys-once]');
  const tokenOut = root.querySelector('[data-keys-token]');
  const dlg = root.querySelector('[data-keys-dialog]');
  const form = root.querySelector('[data-keys-form]');
  const err = root.querySelector('[data-keys-err]');
  const errText = root.querySelector('[data-keys-err-text]');
  const createBtn = root.querySelector('[data-keys-create]');

  const DAY = 86400e3;
  const SCOPES = { 'library:write': ['library', 'write'], 'library:read': ['library', 'read'] };
  const ACCESS = { write: ['library:write'], read: ['library:read'], both: ['library:write', 'library:read'] };

  const scopeList = (scopes) => h('ul', { class: 'pb-scopes' }, scopes.map((s) => {
    const [res, access] = SCOPES[s] || [s, ''];
    return h('li', { class: 'pb-scope', 'data-access': access || 'read' }, h('b', {}, res), h('span', {}, access || s));
  }));

  function expiry(k) {
    if (k.status === 'expired') return h('span', { class: 'pb-badge', 'data-status': 'down' }, h('span', { class: 'pb-icon' }), 'expired');
    if (!k.expiresAt) return h('span', { class: 'pb-mono' }, 'never');
    const left = new Date(k.expiresAt).getTime() - Date.now();
    const days = Math.max(1, Math.round(left / DAY));
    const text = days === 1 ? 'in 1 day' : `in ${days} days`;
    if (left < 7 * DAY) return h('span', { class: 'pb-badge', 'data-status': 'warn', title: when(k.expiresAt) }, h('span', { class: 'pb-icon' }), text);
    return h('time', { datetime: k.expiresAt, title: when(k.expiresAt) }, text);
  }

  function row(k) {
    const revoke = h('button', { type: 'button', class: 'pb-btn pb-btn--ghost pb-btn--sm', 'data-keys-revoke': true },
      k.status === 'expired' ? 'Remove' : 'Revoke');
    revoke.addEventListener('click', () => revokeKey(k, revoke));
    return h('tr', { 'data-key-row': true, 'data-key-id': k.id, 'data-key-status': k.status },
      h('td', {}, h('span', { class: 'pb-table__name', 'data-key-name': true }, k.name), h('div', { class: 'pb-mono loom-keys__hint' }, k.hint)),
      h('td', {}, scopeList(k.scopes)),
      h('td', {}, k.lastUsedAt
        ? h('time', { class: 'pb-reltime', datetime: k.lastUsedAt, title: when(k.lastUsedAt), 'data-key-used': true }, when(k.lastUsedAt))
        : h('span', { class: 'pb-muted', 'data-key-unused': true }, 'never used')),
      h('td', {}, expiry(k)),
      h('td', { class: 'pb-cell-actions' }, revoke));
  }

  function render(keys) {
    body.replaceChildren(...keys.map(row));
    table.hidden = keys.length === 0;
    empty.hidden = keys.length > 0;
    pbInit(body, { only: ['reltime'] });
  }

  async function load() {
    try {
      render((await api('GET', '/api/me/keys')).keys);
      status.textContent = '';
    } catch (x) {
      status.textContent = x.message;
    }
  }

  async function revokeKey(k, btn) {
    const expired = k.status === 'expired';
    const ok = await pbConfirm({
      title: expired ? `Remove ${k.name}?` : `Revoke ${k.name}?`,
      body: expired ? 'It has already expired; this takes it off the list.' : 'Anything using it stops working at once. This can’t be undone; make a new key if you need one.',
      confirm: expired ? 'Remove' : 'Revoke', danger: true,
    });
    if (!ok) return;
    btn.disabled = true;
    try {
      await api('DELETE', `/api/me/keys/${encodeURIComponent(k.id)}`);
      done(expired ? 'Key removed' : 'Key revoked', k.name);
      await load();
    } catch (x) {
      btn.disabled = false;
      fail('Not revoked', x);
    }
  }

  function showErr(msg) {
    errText.textContent = msg;
    err.hidden = !msg;
  }

  // Both "New key" buttons open the dialog; the userscript one fills it in.
  root.querySelectorAll('[data-keys-new]').forEach((b) => b.addEventListener('click', () => {
    form.reset();
    showErr('');
    if (b.dataset.keysPreset === 'userscript') form.elements.name.value = 'userscript';
    dlg.showModal();
    form.elements.name.focus();
  }));

  form.addEventListener('submit', async (e) => {
    if (e.submitter?.value !== 'create') return; // Cancel and Close just close
    e.preventDefault();
    const f = new FormData(form);
    createBtn.disabled = true;
    showErr('');
    try {
      const res = await api('POST', '/api/me/keys', {
        name: String(f.get('name') || '').trim(),
        scopes: ACCESS[f.get('library')] || ACCESS.write,
        expiresIn: Number(f.get('expiresIn') || 0),
      });
      dlg.close('created');
      tokenOut.value = res.token;
      once.hidden = false;
      once.scrollIntoView({ block: 'nearest' });
      tokenOut.focus();
      tokenOut.select();
      await load();
    } catch (x) {
      showErr(x.message);
    } finally {
      createBtn.disabled = false;
    }
  });

  load();
}
