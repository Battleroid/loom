// /admin/users: create users, promote or demote admins, disable and enable
// accounts (PATCH /api/admin/users/{id}). The page reloads after a change
// so the table is always the server's view.
import { pbConfirm } from '/static/vendor/patchbay/patchbay.mjs';
import { api, enterClicks, fail } from './lib.js';

const dlg = document.getElementById('new-user-dialog');
const form = dlg?.querySelector('[data-user-form]');
const err = dlg?.querySelector('[data-user-err]');

form?.addEventListener('submit', async (e) => {
  if (!e.submitter || e.submitter.value !== 'create') return; // Cancel and Close just close
  e.preventDefault();
  const f = new FormData(form);
  const btn = e.submitter;
  btn.disabled = true;
  err.hidden = true;
  try {
    await api('POST', '/api/admin/users', {
      username: String(f.get('username') || ''),
      email: String(f.get('email') || ''),
      password: String(f.get('password') || ''),
      admin: f.get('admin') === 'on',
    });
    location.reload();
  } catch (x) {
    err.textContent = x.message;
    err.hidden = false;
  } finally {
    btn.disabled = false;
  }
});

document.addEventListener('click', async (e) => {
  const b = e.target instanceof Element ? e.target.closest('button[data-user-role],button[data-user-status]') : null;
  if (!b) return;
  const row = b.closest('[data-user-row]');
  const name = row.dataset.username;
  const body = {};
  let confirm = null;
  if (b.dataset.userRole) {
    body.role = b.dataset.userRole;
    confirm = body.role === 'admin'
      ? { title: `Make ${name} an admin?`, body: 'Admins own every board and project on this server and manage users. Their open boards reconnect as owner.', confirm: 'Make admin' }
      : { title: `Make ${name} a regular user?`, body: 'They keep the roles they were given on boards and projects, and lose the rest. Their open boards reconnect.', confirm: 'Make user', danger: true };
  } else {
    body.status = b.dataset.userStatus;
    confirm = body.status === 'disabled'
      ? { title: `Disable ${name}?`, body: 'They are signed out everywhere and shut out of any board they have open. Their boards and roles are kept; you can enable them again.', confirm: 'Disable user', danger: true }
      : { title: `Enable ${name}?`, body: 'They can sign in again, with the roles they had.', confirm: 'Enable user' };
  }
  if (!(await pbConfirm(confirm))) return;
  try {
    await api('PATCH', `/api/admin/users/${encodeURIComponent(row.dataset.userId)}`, body);
    location.reload();
  } catch (x) {
    fail('Not changed', x);
  }
});

if (dlg) enterClicks(dlg, () => dlg.querySelector('[data-user-create]'));

// Reset 2FA: the admin confirms it's them (password and, with their own
// second factor, a code) in dialog#mfa-reset-dialog; the user's factors go,
// their sessions end and their boards close (POST /api/admin/users/{id}/mfa/reset).
const resetDlg = document.getElementById('mfa-reset-dialog');
let resetting = null;
document.addEventListener('click', (e) => {
  const b = e.target instanceof Element ? e.target.closest('button[data-user-mfa-reset]') : null;
  if (!b || !resetDlg) return;
  const row = b.closest('[data-user-row]');
  resetting = row.dataset.userId;
  resetDlg.querySelector('form').reset();
  resetDlg.querySelector('[data-mfa-reset-title]').textContent = `Reset two-factor authentication for ${row.dataset.username}?`;
  resetDlg.querySelector('[data-mfa-reset-err]').hidden = true;
  resetDlg.showModal();
});
resetDlg?.querySelector('form').addEventListener('submit', async (e) => {
  if (e.submitter?.value !== 'go') return;
  e.preventDefault();
  const form = e.currentTarget;
  if (!form.reportValidity()) return;
  const f = new FormData(form);
  const btn = e.submitter;
  const box = resetDlg.querySelector('[data-mfa-reset-err]');
  btn.disabled = true;
  box.hidden = true;
  try {
    await api('POST', `/api/admin/users/${encodeURIComponent(resetting)}/mfa/reset`, {
      current: String(f.get('current') || ''), code: String(f.get('code') || '').trim(),
    });
    resetDlg.close('done');
    location.reload();
  } catch (x) {
    box.querySelector('[data-mfa-reset-err-text]').textContent = x.message;
    box.hidden = false;
  } finally {
    btn.disabled = false;
  }
});
if (resetDlg) enterClicks(resetDlg, () => resetDlg.querySelector('[data-mfa-reset-go]'));
