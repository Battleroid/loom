// /settings: display name (PATCH /api/me), password
// (POST /api/me/password) and the single sign-on link (/api/me/sso/*).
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

// Sign-in: link or unlink the single sign-on account. Both ask "confirm
// it's you" in dialog#sso-proof first (the password and a second factor, or
// nothing for an account without a password, which a recent sign-in covers).
// Linking then goes to the provider and comes back to /settings?sso=linked.
const proofDlg = document.getElementById('sso-proof');
let pending = null; // { run, passkey }

function showErr(msg) {
  const box = proofDlg.querySelector('[data-sso-err]');
  box.querySelector('[data-sso-err-text]').textContent = msg || '';
  box.hidden = !msg;
}

function proof() {
  const f = new FormData(proofDlg.querySelector('form'));
  return { current: String(f.get('current') || ''), code: String(f.get('code') || '').trim(), passkey: pending?.passkey || '' };
}

function ask(title, sub, go, run) {
  proofDlg.querySelector('form').reset();
  proofDlg.querySelector('[data-sso-proof-title]').textContent = title;
  proofDlg.querySelector('[data-sso-proof-sub]').textContent = sub;
  proofDlg.querySelector('[data-sso-proof-go]').textContent = go;
  showErr('');
  pending = { run, passkey: '' };
  proofDlg.showModal();
  proofDlg.querySelector('input[name=current]')?.focus();
}

async function runProof(btn) {
  const form = proofDlg.querySelector('form');
  if (!form.reportValidity()) return;
  showErr('');
  btn.disabled = true;
  try {
    await pending.run(proof());
  } catch (x) {
    showErr(x.message);
    pending.passkey = ''; // a proof works once
  } finally {
    btn.disabled = false;
  }
}

if (proofDlg) {
  proofDlg.querySelector('form').addEventListener('submit', (e) => {
    if (e.submitter?.value !== 'go') return; // Cancel and Close just close
    e.preventDefault();
    runProof(e.submitter);
  });
  proofDlg.addEventListener('close', () => { pending = null; });
  const pk = proofDlg.querySelector('[data-sso-proof-passkey]');
  if (pk) {
    import('./webauthn.js').then(({ assertion, message, supported }) => {
      if (supported()) pk.hidden = false;
      pk.addEventListener('click', async () => {
        const pw = proofDlg.querySelector('input[name=current]');
        if (pw && !pw.reportValidity()) return;
        showErr('');
        try {
          const opts = await api('POST', '/api/me/mfa/reauth/passkey');
          pending.passkey = JSON.stringify(await assertion(opts));
        } catch (x) {
          showErr(message(x) || x.message);
          return;
        }
        runProof(proofDlg.querySelector('[data-sso-proof-go]'));
      });
    });
  }
}

document.querySelector('[data-sso-link]')?.addEventListener('click', (e) => {
  const name = e.currentTarget.dataset.ssoName;
  ask(`Link your ${name} account`, `Then ${name} asks you to sign in there, and you come back here.`, `Continue to ${name}`, async (p) => {
    const res = await api('POST', '/api/me/sso/link', p);
    location.assign(res.url);
  });
});

document.querySelector('[data-sso-unlink]')?.addEventListener('click', (e) => {
  const { ssoName: name, provider } = e.currentTarget.dataset;
  ask(`Unlink your ${name} account?`, `You won't be able to sign in with ${name} until you link it again.`, 'Unlink', async (p) => {
    await api('POST', '/api/me/sso/unlink', { ...p, provider });
    location.assign('/settings?sso=unlinked#settings-signin');
  });
});

// Back from linking (the redirect carries no fragment): show the section.
if (new URLSearchParams(location.search).has('sso')) document.getElementById('settings-signin')?.scrollIntoView({ block: 'start' });
