// Passkeys (WebAuthn), ported from snap-share. The server sends ceremony
// options as JSON (the PublicKeyCredential*OptionsJSON forms under
// "publicKey") and takes the credential back as
// PublicKeyCredential.toJSON() would give it; both are converted by hand in
// browsers without those methods.
//
// Markup (no inline handlers; everything is wired here):
//   button[data-webauthn="login"]  sign-in page: a passkey sign-in, then go
//     to the answer's redirect. data-next is where.
//   button[data-webauthn="mfa"]    /login/2fa: the passkey as second step.
//   [data-webauthn-error]          a kit Notice; the nearest one shows failures.
//   [data-webauthn-only]           hidden until the browser has WebAuthn.
// Settings (js/mfa.js) imports the helpers below.

export function fromB64url(s) {
  const b64 = String(s).replace(/-/g, '+').replace(/_/g, '/');
  const bin = atob(b64 + '==='.slice((b64.length + 3) % 4));
  const out = new Uint8Array(bin.length);
  for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i);
  return out.buffer;
}

export function toB64url(buf) {
  const bytes = ArrayBuffer.isView(buf) ? new Uint8Array(buf.buffer, buf.byteOffset, buf.byteLength) : new Uint8Array(buf);
  let bin = '';
  for (const b of bytes) bin += String.fromCharCode(b);
  return btoa(bin).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '');
}

const descriptors = (list) => (list || []).map((d) => ({ ...d, id: fromB64url(d.id) }));

/** creationOptions turns the server's JSON into options for credentials.create(). */
export function creationOptions(json, PKC = globalThis.PublicKeyCredential) {
  const o = json.publicKey;
  if (typeof PKC?.parseCreationOptionsFromJSON === 'function') return PKC.parseCreationOptionsFromJSON(o);
  return {
    ...o,
    challenge: fromB64url(o.challenge),
    user: { ...o.user, id: fromB64url(o.user.id) },
    excludeCredentials: descriptors(o.excludeCredentials),
  };
}

/** requestOptions turns the server's JSON into options for credentials.get(). */
export function requestOptions(json, PKC = globalThis.PublicKeyCredential) {
  const o = json.publicKey;
  if (typeof PKC?.parseRequestOptionsFromJSON === 'function') return PKC.parseRequestOptionsFromJSON(o);
  return { ...o, challenge: fromB64url(o.challenge), allowCredentials: descriptors(o.allowCredentials) };
}

/** credentialJSON is cred.toJSON(), by hand where the browser lacks it. */
export function credentialJSON(cred) {
  if (typeof cred.toJSON === 'function') return cred.toJSON();
  const r = cred.response;
  const response = { clientDataJSON: toB64url(r.clientDataJSON) };
  if (r.attestationObject) {
    response.attestationObject = toB64url(r.attestationObject);
    if (typeof r.getTransports === 'function') response.transports = r.getTransports();
  } else {
    response.authenticatorData = toB64url(r.authenticatorData);
    response.signature = toB64url(r.signature);
    if (r.userHandle) response.userHandle = toB64url(r.userHandle);
  }
  const out = { id: cred.id, rawId: toB64url(cred.rawId), type: cred.type, response };
  if (cred.authenticatorAttachment) out.authenticatorAttachment = cred.authenticatorAttachment;
  out.clientExtensionResults = typeof cred.getClientExtensionResults === 'function' ? cred.getClientExtensionResults() : {};
  return out;
}

/** message is what to show for a failed ceremony; "" for nothing. A cancelled request reads the same whether or not a passkey exists. */
export function message(err) {
  switch (err?.name) {
    case 'AbortError':
      return '';
    case 'NotAllowedError':
      return 'The passkey request was cancelled or timed out.';
    case 'InvalidStateError':
      return 'This passkey is already added.';
    case 'SecurityError':
      return "Passkeys don't work on this address.";
    case 'Failure':
      return err.message;
    default:
      return err?.message || "Your browser couldn't use a passkey.";
  }
}

export const isPath = (p) => typeof p === 'string' && p.startsWith('/') && !p.startsWith('//') && !p.startsWith('/\\');

export class Failure extends Error {
  constructor(msg, redirect) {
    super(msg);
    this.name = 'Failure';
    this.redirect = redirect;
  }
}

/** post sends a form (URLSearchParams) or JSON (a string) and returns the JSON answer. */
export async function post(url, body) {
  const headers = { Accept: 'application/json' };
  if (typeof body === 'string') headers['Content-Type'] = 'application/json';
  let res;
  try {
    res = await fetch(url, { method: 'POST', body, headers, credentials: 'same-origin', redirect: 'error' });
  } catch {
    throw new Failure('Could not reach the server. Try again.');
  }
  const data = await res.json().catch(() => ({}));
  if (!res.ok) throw new Failure(data.error || 'Something went wrong.', data.redirect);
  return data;
}

export const supported = () => typeof globalThis.PublicKeyCredential === 'function' && !!navigator.credentials;

/** assertion runs credentials.get() for options the server sent and returns the credential as JSON. */
export async function assertion(opts) {
  const cred = await navigator.credentials.get({ publicKey: requestOptions(opts) });
  return credentialJSON(cred);
}

/** attestation runs credentials.create() for options the server sent and returns the credential as JSON. */
export async function attestation(opts) {
  const cred = await navigator.credentials.create({ publicKey: creationOptions(opts) });
  return credentialJSON(cred);
}

const go = (path) => location.assign(isPath(path) ? path : '/');

function showError(el, msg) {
  let box = null;
  for (let n = el; n && n.querySelector && !box; n = n.parentElement) box = n.querySelector('[data-webauthn-error]');
  if (!box) return;
  box.querySelector('.pb-notice__title').textContent = msg;
  box.hidden = !msg;
}

function busy(el, on) {
  el.disabled = on;
  el.toggleAttribute('aria-busy', on);
}

async function login(button) {
  showError(button, '');
  busy(button, true);
  try {
    const opts = await post('/login/passkey/begin', new URLSearchParams({ next: button.dataset.next || '' }));
    const data = await post('/login/passkey/finish', JSON.stringify(await assertion(opts)));
    go(data.redirect);
  } catch (err) {
    showError(button, message(err));
    busy(button, false);
  }
}

// The second step after the password.
async function mfa(button) {
  showError(button, '');
  busy(button, true);
  try {
    const opts = await post('/login/2fa/passkey/begin');
    const data = await post('/login/2fa/passkey/finish', JSON.stringify(await assertion(opts)));
    go(data.redirect);
  } catch (err) {
    if (err?.redirect && isPath(err.redirect)) {
      go(err.redirect);
      return;
    }
    showError(button, message(err));
    busy(button, false);
  }
}

if (globalThis.document) {
  if (supported()) document.querySelectorAll('[data-webauthn-only]').forEach((el) => { el.hidden = false; });
  document.addEventListener('click', (e) => {
    const button = e.target instanceof Element ? e.target.closest('button[data-webauthn]') : null;
    if (!button) return;
    if (!supported()) {
      showError(button, "This browser can't use passkeys.");
      return;
    }
    if (button.dataset.webauthn === 'login') login(button);
    else if (button.dataset.webauthn === 'mfa') mfa(button);
  });
}
