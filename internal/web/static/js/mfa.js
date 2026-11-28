// /settings, Two-factor authentication (templates/_partials/mfa.html):
// authenticator app (TOTP) setup with the kit's QR code, passkeys,
// recovery codes. Every change goes through dialog#mfa-proof ("confirm it's
// you": the password and, once a factor is on, a code or a passkey), whose
// fields are sent with the change as accounts.Proof. The page reloads after
// a change so it always shows the server's view.
import { pbQRCode, pbToast } from '/static/vendor/patchbay/patchbay.mjs';
import { api, done, enterClicks, fail } from './lib.js';
import { assertion, attestation, message, supported } from './webauthn.js';

const root = document.querySelector('[data-mfa]');

function errBox(dlg) {
  const box = dlg.querySelector('[data-mfa-err]');
  return (msg) => {
    box.querySelector('[data-mfa-err-text]').textContent = msg || '';
    box.hidden = !msg;
  };
}

// The confirm-it's-you dialog. ask({title, sub, go, run, register}) opens it;
// run(proof) does the change and its answer resolves the promise. A failure
// stays in the dialog. With register set, a passkey proof waits for
// Continue: making a passkey is a second ceremony, which needs its own click.
const proofDlg = document.getElementById('mfa-proof');
let pending = null; // { run, resolve, register, passkey }

function ask(opts) {
  const form = proofDlg.querySelector('form');
  form.reset();
  proofDlg.querySelector('[data-mfa-proof-title]').textContent = opts.title;
  proofDlg.querySelector('[data-mfa-proof-sub]').textContent = opts.sub || '';
  proofDlg.querySelector('[data-mfa-proof-go]').textContent = opts.go || 'Continue';
  const pk = proofDlg.querySelector('[data-mfa-proof-passkey]');
  if (pk) {
    pk.disabled = false;
    pk.lastChild.textContent = 'Use a passkey';
  }
  errBox(proofDlg)('');
  return new Promise((resolve) => {
    pending = { ...opts, resolve, passkey: '' };
    proofDlg.showModal();
    proofDlg.querySelector('input[name=current]').focus();
  });
}

function proofOf(form) {
  const f = new FormData(form);
  return { current: String(f.get('current') || ''), code: String(f.get('code') || '').trim(), passkey: pending?.passkey || '' };
}

async function runProof(btn) {
  const form = proofDlg.querySelector('form');
  if (!form.reportValidity()) return;
  const show = errBox(proofDlg);
  show('');
  btn.disabled = true;
  try {
    const out = await pending.run(proofOf(form));
    const p = pending;
    pending = null;
    proofDlg.close('done');
    p.resolve(out);
  } catch (x) {
    show(message(x) || x.message);
    if (pending) pending.passkey = ''; // a proof works once
    const pk = proofDlg.querySelector('[data-mfa-proof-passkey]');
    if (pk) {
      pk.disabled = false;
      pk.lastChild.textContent = 'Use a passkey';
    }
  } finally {
    btn.disabled = false;
  }
}

if (proofDlg) {
  proofDlg.addEventListener('close', () => {
    if (pending) {
      const p = pending;
      pending = null;
      p.resolve(null);
    }
  });
  proofDlg.querySelector('form').addEventListener('submit', (e) => {
    const v = e.submitter?.value;
    if (v !== 'go') return; // Cancel and Close just close
    e.preventDefault();
    runProof(e.submitter);
  });
  proofDlg.querySelector('[data-mfa-proof-passkey]')?.addEventListener('click', async (e) => {
    const btn = e.currentTarget;
    const form = proofDlg.querySelector('form');
    const pw = form.querySelector('input[name=current]');
    if (!pw.reportValidity()) return;
    const show = errBox(proofDlg);
    show('');
    if (!supported()) {
      show("This browser can't use passkeys.");
      return;
    }
    btn.disabled = true;
    try {
      const opts = await api('POST', '/api/me/mfa/reauth/passkey');
      pending.passkey = JSON.stringify(await assertion(opts));
    } catch (x) {
      show(message(x) || x.message);
      btn.disabled = false;
      return;
    }
    const code = form.querySelector('input[name=code]');
    if (code) code.value = '';
    if (pending.register) {
      btn.lastChild.textContent = 'Passkey confirmed';
      proofDlg.querySelector('[data-mfa-proof-go]').focus();
      return;
    }
    runProof(proofDlg.querySelector('[data-mfa-proof-go]'));
  });
}

// Recovery codes, shown once. Closing the dialog reloads the page.
const codesDlg = document.getElementById('mfa-codes');
function showCodes(codes) {
  const list = codesDlg.querySelector('[data-mfa-codes]');
  list.replaceChildren(...codes.map((c) => Object.assign(document.createElement('li'), { textContent: c })));
  const copy = codesDlg.querySelector('[data-mfa-codes-copy]');
  if (copy) copy.dataset.copyValue = codes.join('\n'); // the kit's Copy would join the items with nothing
  codesDlg.addEventListener('close', () => location.reload(), { once: true });
  codesDlg.showModal();
}
codesDlg?.querySelector('[data-mfa-codes-download]')?.addEventListener('click', () => {
  const codes = [...codesDlg.querySelectorAll('[data-mfa-codes] li')].map((li) => li.textContent);
  const text = `loom recovery codes for ${location.host}\nEach one works once.\n\n${codes.join('\n')}\n`;
  const a = document.createElement('a');
  a.href = URL.createObjectURL(new Blob([text], { type: 'text/plain' }));
  a.download = `loom-recovery-codes-${location.hostname}.txt`;
  document.body.append(a);
  a.click();
  a.remove();
  setTimeout(() => URL.revokeObjectURL(a.href), 1000);
});

function finished(res, title, body) {
  if (res?.recoveryCodes?.length) {
    showCodes(res.recoveryCodes);
    return;
  }
  done(title, body);
  setTimeout(() => location.reload(), 600);
}

// Authenticator app.
const totpDlg = document.getElementById('mfa-totp');

async function totpSetup() {
  const enabled = root.dataset.mfaEnabled === 'true';
  const setup = await ask({
    title: 'Set up an authenticator app',
    sub: enabled ? 'Confirm it’s you. Codes from an app set up before stop working once the new one is on.' : 'Confirm it’s you with your password.',
    run: (proof) => api('POST', '/api/me/mfa/totp', proof),
  });
  if (!setup) return;
  const fig = totpDlg.querySelector('[data-mfa-qr]');
  fig.dataset.qr = setup.uri;
  fig.querySelector('.pb-qr__code').replaceChildren();
  pbQRCode(fig);
  totpDlg.querySelector('[data-mfa-account]').textContent = setup.account;
  totpDlg.querySelector('[data-mfa-secret]').value = setup.secret;
  const form = totpDlg.querySelector('form');
  form.reset();
  totpDlg.querySelector('[data-mfa-secret]').value = setup.secret;
  errBox(totpDlg)('');
  totpDlg.showModal();
  totpDlg.querySelector('input[name=code]').focus();
}

totpDlg?.querySelector('form').addEventListener('submit', async (e) => {
  if (e.submitter?.value !== 'go') return;
  e.preventDefault();
  const form = e.currentTarget;
  if (!form.reportValidity()) return;
  const btn = e.submitter;
  const show = errBox(totpDlg);
  show('');
  btn.disabled = true;
  try {
    const res = await api('POST', '/api/me/mfa/totp/confirm', { code: String(new FormData(form).get('code') || '') });
    totpDlg.close('done');
    finished(res, 'Authenticator app set up', 'Sign-ins now ask for a code from it.');
  } catch (x) {
    show(x.message);
  } finally {
    btn.disabled = false;
  }
});

// Passkeys.
async function passkeyAdd() {
  if (!supported()) {
    fail('No passkeys here', new Error("This browser can't use passkeys."));
    return;
  }
  const res = await ask({
    title: 'Add a passkey',
    sub: 'Confirm it’s you, then your browser asks where to save the passkey.',
    register: true,
    run: async (proof) => {
      const opts = await api('POST', '/api/me/mfa/passkeys/begin', proof);
      const credential = await attestation(opts);
      return api('POST', '/api/me/mfa/passkeys/finish', { credential });
    },
  });
  if (res) finished(res, 'Passkey added', `${res.passkey?.name || 'Passkey'} signs you in now.`);
}

const renameDlg = document.getElementById('mfa-rename');
let renaming = null;
renameDlg?.querySelector('form').addEventListener('submit', async (e) => {
  if (e.submitter?.value !== 'go') return;
  e.preventDefault();
  const form = e.currentTarget;
  if (!form.reportValidity()) return;
  const btn = e.submitter;
  btn.disabled = true;
  try {
    await api('PATCH', `/api/me/mfa/passkeys/${encodeURIComponent(renaming)}`, { name: String(new FormData(form).get('name') || '') });
    renameDlg.close('done');
    location.reload();
  } catch (x) {
    errBox(renameDlg)(x.message);
  } finally {
    btn.disabled = false;
  }
});

root?.addEventListener('click', async (e) => {
  const b = e.target instanceof Element ? e.target.closest('button') : null;
  if (!b) return;
  try {
    if (b.matches('[data-mfa-totp-setup]')) await totpSetup();
    else if (b.matches('[data-mfa-totp-remove]')) {
      const res = await ask({
        title: 'Turn off the authenticator app?', go: 'Turn off',
        sub: 'Codes from it stop working. Without a passkey, your password alone signs you in again.',
        run: (proof) => api('POST', '/api/me/mfa/totp/remove', proof),
      });
      if (res) finished(res, 'Authenticator app removed');
    } else if (b.matches('[data-mfa-recovery-new]')) {
      const res = await ask({
        title: 'Make new recovery codes?', go: 'Make new codes',
        sub: 'The codes you have now stop working.',
        run: (proof) => api('POST', '/api/me/mfa/recovery', proof),
      });
      if (res) finished(res, 'New recovery codes');
    } else if (b.matches('[data-mfa-passkey-add]')) await passkeyAdd();
    else if (b.matches('[data-mfa-passkey-rename]')) {
      const row = b.closest('[data-mfa-passkey-row]');
      renaming = row.dataset.passkeyId;
      renameDlg.querySelector('form').reset();
      renameDlg.querySelector('input[name=name]').value = row.dataset.passkeyName;
      errBox(renameDlg)('');
      renameDlg.showModal();
    } else if (b.matches('[data-mfa-passkey-remove]')) {
      const row = b.closest('[data-mfa-passkey-row]');
      const res = await ask({
        title: `Remove ${row.dataset.passkeyName}?`, go: 'Remove passkey',
        sub: 'It stops working for this account at once. The passkey stays on your device until you delete it there.',
        run: (proof) => api('POST', `/api/me/mfa/passkeys/${encodeURIComponent(row.dataset.passkeyId)}/remove`, proof),
      });
      if (res) finished(res, 'Passkey removed');
    }
  } catch (x) {
    pbToast({ title: 'Not changed', body: x.message, status: 'down' });
  }
});

// Enter in a field clicks the dialog's main button, not the head's Close.
for (const [dlg, sel] of [[proofDlg, '[data-mfa-proof-go]'], [totpDlg, '[data-mfa-totp-confirm]'], [renameDlg, '[data-mfa-rename-go]']]) {
  if (dlg) enterClicks(dlg, () => dlg.querySelector(sel));
}
