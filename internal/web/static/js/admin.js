// The admin panel (/admin/*). Users: create users, promote or demote admins,
// disable and enable accounts (PATCH /api/admin/users/{id}), reset a user's
// 2FA. Invites: make a link or email invite, revoke one. Overview: send a
// test email. Single sign-on: test the issuer's discovery document. Pages
// reload after a change so tables are always the server's view.
import { pbConfirm, pbInit } from '/static/vendor/patchbay/patchbay.mjs';
import { api, done, enterClicks, fail, h } from './lib.js';

// Row menus are popovers: close the open one before a dialog takes focus.
function closeMenu(el) {
  const menu = el.closest('[popover]');
  if (menu && menu.matches(':popover-open')) menu.hidePopover();
}

function showErr(box, msg) {
  box.querySelector('.pb-notice__title').textContent = msg;
  box.hidden = false;
}

// --- users ------------------------------------------------------------------

const dlg = document.getElementById('new-user-dialog');
const form = dlg?.querySelector('[data-user-form]');
const err = dlg?.querySelector('[data-user-err]');

form?.addEventListener('submit', async (e) => {
  if (!e.submitter || e.submitter.value !== 'create') return; // Cancel and Close just close
  e.preventDefault();
  if (!form.reportValidity()) return;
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
    showErr(err, x.message);
  } finally {
    btn.disabled = false;
  }
});
dlg?.addEventListener('pb:show', () => {
  form.reset();
  err.hidden = true;
});

document.addEventListener('click', async (e) => {
  const b = e.target instanceof Element ? e.target.closest('button[data-user-role],button[data-user-status]') : null;
  if (!b) return;
  closeMenu(b);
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
  closeMenu(b);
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

// --- invites ----------------------------------------------------------------

const inv = document.getElementById('invite-dialog');
const invForm = inv?.querySelector('[data-invite-form]');
let invMade = false; // an invite was made: reload when the dialog closes

function invKind() {
  return String(new FormData(invForm).get('kind') || 'link');
}

// Email invites need the address; a link's is only a pre-fill.
function invSync() {
  const email = invKind() === 'email';
  const input = invForm.querySelector('#inv-email');
  input.required = email;
  inv.querySelector('[data-invite-email-opt]').hidden = email;
  inv.querySelector('[data-invite-email-help]').textContent = email
    ? 'The invite goes to this address, and the account keeps it.'
    : 'Pre-fills their form. They can change it.';
  inv.querySelector('[data-invite-create]').textContent = email ? 'Send invite' : 'Create link';
}

function invStep(step) {
  inv.querySelector('[data-invite-step=form]').hidden = step !== 'form';
  inv.querySelector('[data-invite-step=done]').hidden = step !== 'done';
  inv.querySelector('[data-invite-create]').hidden = step !== 'form';
  inv.querySelector('[data-invite-cancel]').hidden = step !== 'form';
  inv.querySelector('[data-invite-done]').hidden = step !== 'done';
}

inv?.addEventListener('pb:show', () => {
  invForm.reset();
  invMade = false;
  inv.querySelector('[data-invite-err]').hidden = true;
  invStep('form');
  invSync();
});
invForm?.addEventListener('change', (e) => {
  if (e.target instanceof HTMLInputElement && e.target.name === 'kind') invSync();
});
inv?.addEventListener('close', () => {
  if (invMade) location.reload();
});
invForm?.addEventListener('submit', async (e) => {
  if (e.submitter?.value !== 'create') return;
  e.preventDefault();
  if (!invForm.reportValidity()) return;
  const f = new FormData(invForm);
  const btn = e.submitter;
  const box = inv.querySelector('[data-invite-err]');
  btn.disabled = true;
  box.hidden = true;
  try {
    const kind = invKind();
    const res = await api('POST', '/api/admin/invites', {
      kind,
      email: String(f.get('email') || '').trim(),
      role: String(f.get('role') || 'user'),
      expiresIn: Number(f.get('expiresIn') || 0),
    });
    invMade = true;
    invStep('done');
    const link = inv.querySelector('[data-invite-link]');
    const sent = inv.querySelector('[data-invite-sent]');
    link.hidden = !res.url;
    sent.hidden = !!res.url;
    if (res.url) {
      const url = inv.querySelector('[data-invite-url]');
      url.value = res.url;
      url.select();
    } else {
      inv.querySelector('[data-invite-sent-text]').textContent = `Invite sent to ${res.invite.email}.`;
    }
  } catch (x) {
    showErr(box, x.message);
  } finally {
    btn.disabled = false;
  }
});
if (inv) enterClicks(inv, () => inv.querySelector('[data-invite-create]:not([hidden])'));

document.addEventListener('click', async (e) => {
  const b = e.target instanceof Element ? e.target.closest('button[data-invite-revoke]') : null;
  if (!b) return;
  closeMenu(b);
  const row = b.closest('[data-invite-row]');
  const ok = await pbConfirm({
    title: 'Revoke this invite?',
    body: 'Its link stops working at once. No account is touched; you can make a new invite any time.',
    confirm: 'Revoke invite', danger: true,
  });
  if (!ok) return;
  try {
    await api('DELETE', `/api/admin/invites/${encodeURIComponent(row.dataset.inviteId)}`);
    location.reload();
  } catch (x) {
    fail('Not revoked', x);
  }
});

// --- overview: test email ---------------------------------------------------

document.querySelector('[data-mail-test]')?.addEventListener('click', async (e) => {
  const btn = e.currentTarget;
  const line = document.querySelector('[data-mail-test-result]');
  btn.disabled = true;
  try {
    const res = await api('POST', '/api/admin/mail/test');
    done('Test email sent', `Check ${res.to}.`);
    if (line) line.textContent = `Sent to ${res.to}. If it doesn't arrive, check the server log and the spam folder.`;
  } catch (x) {
    fail('Not sent', x);
  } finally {
    btn.disabled = false;
  }
});

// --- single sign-on: discovery test -----------------------------------------

document.querySelector('[data-sso-test]')?.addEventListener('click', async (e) => {
  const btn = e.currentTarget;
  const out = document.querySelector('[data-sso-result]');
  const notice = out.querySelector('[data-sso-result-notice]');
  const list = out.querySelector('[data-sso-endpoints]');
  btn.disabled = true;
  try {
    const d = await api('POST', '/api/admin/sso/test');
    notice.dataset.status = d.ok ? 'ok' : 'down';
    out.querySelector('[data-sso-result-icon]').className = `pb-icon pb-icon--status-${d.ok ? 'ok' : 'down'}`;
    out.querySelector('[data-sso-result-title]').textContent = d.ok
      ? `Discovery works (${d.ms} ms)`
      : 'Discovery failed';
    out.querySelector('[data-sso-result-body]').textContent = d.ok
      ? `Issuer ${d.issuer}, reached ${d.via === 'netguard' ? 'as a public address' : 'directly (a private address, as configured)'}.`
      : d.error;
    list.replaceChildren(...Object.entries(d.endpoints || {}).map(([k, v]) =>
      h('div', {}, h('dt', {}, k.replace(/_/g, ' ')), h('dd', { class: 'pb-mono' }, v))));
    out.hidden = false;
  } catch (x) {
    fail('Not tested', x);
  } finally {
    btn.disabled = false;
  }
});

// --- audit log: decorate the kit TableTools table --------------------------
//
// The kit draws every cell as text from the JSON block (internal/admin/
// audittable.go) and redraws the table whenever a row opens or closes. After
// each draw: the time becomes relative with the exact time as its tooltip,
// the actor gets an avatar, the action its badge, and an open row a "Raw"
// toggle with the stored JSON. Rows get data-audit-row and data-action for
// tests; decorations add no tab stops, so the grid stays one.

const WIDE = new Set(['Target', 'User agent', 'Error', 'Subject', 'Request id']);

// An audit action as a kit scope token: "invite.create" shows as [invite | create]. The resource is the bold left
// part; the action's tint says what kind of event it was: sign-ins and reads plain, creates and changes accent,
// removals and failures red (status down/warn, from internal/admin AuditRow.Status).
function scopeToken(action, status) {
  const dot = action.indexOf('.');
  const resource = dot < 0 ? action : action.slice(0, dot);
  const verb = dot < 0 ? '' : action.slice(dot + 1).replace(/[._]/g, ' ');
  const danger = status === 'down' || status === 'warn';
  const cls = 'pb-scope loom-audit__scope' + (danger ? ' pb-scope--admin' : '');
  return h('span', { class: cls, 'data-access': status === 'ok' ? 'read' : 'write', 'data-audit-action': action, title: action },
    h('b', {}, resource), verb ? h('span', {}, verb) : null);
}
const audit = document.querySelector('[data-audit].pb-dt');
if (audit) {
  const scroll = audit.querySelector('.pb-tablescroll');
  const rows = () => (typeof audit.pbRows === 'function' ? audit.pbRows() : []);
  const decorate = () => {
    const data = rows();
    for (const tr of scroll.querySelectorAll('tbody tr[data-i]')) {
      const r = data[Number(tr.dataset.i)];
      if (!r || tr.dataset.auditRow !== undefined) continue;
      tr.dataset.auditRow = '';
      tr.dataset.action = r.action;
      tr.dataset.actor = r.name || '';
      const at = tr.querySelector('td[data-k=at]');
      if (at) {
        const t = h('time', { class: 'pb-reltime', datetime: r.atIso, title: r.atFull, tabindex: '-1' }, r.at);
        at.replaceChildren(t);
      }
      const who = tr.querySelector('td[data-k=actor]');
      if (who) {
        who.replaceChildren(r.name
          ? h('span', { class: 'loom-audit__who-cell' }, h('span', { class: 'pb-avatar pb-avatar--sm loom-avatar', 'data-avatar': true, 'data-name': r.name, 'aria-hidden': 'true' }, r.avatar ? h('img', { src: r.avatar, alt: '', loading: 'lazy', decoding: 'async', 'data-avatar-img': true }) : null), h('span', { class: 'pb-mono' }, r.actor))
          : h('span', { class: 'loom-meta' }, 'system'));
      }
      const act = tr.querySelector('td[data-k=action]');
      if (act) act.replaceChildren(scopeToken(r.action, r.status));
      const tg = tr.querySelector('td[data-k=target]');
      if (tg) tg.title = r.target;
      const ip = tr.querySelector('td[data-k=ip]');
      if (ip) ip.classList.add('loom-meta');
      const detail = tr.nextElementSibling;
      if (detail && detail.classList.contains('pb-dt__detail')) {
        detail.dataset.auditDetail = '';
        // Long values (the full target, a user agent) take a whole line.
        for (const dt of detail.querySelectorAll('dt')) {
          if (WIDE.has(dt.textContent)) dt.parentElement.classList.add('loom-audit__wide');
        }
        if (r.raw) {
          const pre = h('pre', { class: 'pb-mono loom-audit__json' }, r.raw);
          detail.firstElementChild.append(h('details', { class: 'loom-audit__raw', 'data-audit-raw': true }, h('summary', {}, h('span', { class: 'pb-icon pb-icon--chevron-right', 'aria-hidden': 'true' }), 'Raw'), pre));
        }
      }
    }
    pbInit(scroll, { only: ['reltime', 'avatar'] });
  };
  new MutationObserver(decorate).observe(scroll, { childList: true });
  decorate();
}
