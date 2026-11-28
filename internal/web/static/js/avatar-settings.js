// Settings, profile picture (templates/_partials/avatar-settings.html):
// GET/POST/DELETE /api/me/avatar. Pick or drop a picture, see it cropped to
// the square the server will make, then send it. The server sniffs, crops and
// re-encodes it; nothing here is trusted.
import pbInit from '/static/vendor/patchbay/patchbay.mjs';
import { api, done, fail } from './lib.js';

const MAX = 5 << 20;
const TYPES = ['image/png', 'image/jpeg', 'image/webp', 'image/gif'];

const root = document.querySelector('[data-avatar-settings]');
if (root) init(root);

function init(root) {
  const $ = (s) => root.querySelector(`[${s}]`);
  const drop = $('data-avatar-drop');
  const input = $('data-avatar-input');
  const pending = $('data-avatar-pending');
  const preview = $('data-avatar-preview');
  const fileName = $('data-avatar-file');
  const save = $('data-avatar-save');
  const cancel = $('data-avatar-cancel');
  const remove = $('data-avatar-remove');
  const err = $('data-avatar-error');
  const status = $('data-avatar-status');
  let now = $('data-avatar-now');
  let name = '';
  let file = null;
  let blobURL = '';

  const showErr = (msg) => {
    err.textContent = msg || '';
    err.hidden = !msg;
  };

  // The kit binds an avatar once, so every change is a fresh element.
  function paint(avatar) {
    const el = document.createElement('span');
    el.className = now.className;
    el.setAttribute('data-avatar', '');
    el.setAttribute('data-avatar-now', '');
    el.setAttribute('data-name', name);
    if (avatar) {
      const img = document.createElement('img');
      img.alt = '';
      img.src = avatar.url256;
      img.addEventListener('error', () => paint(null));
      el.append(img);
    }
    now.replaceWith(el);
    now = el;
    pbInit(el);
    remove.hidden = !avatar;
  }

  function clearPending() {
    file = null;
    input.value = '';
    pending.hidden = true;
    if (blobURL) URL.revokeObjectURL(blobURL);
    blobURL = '';
    preview.removeAttribute('src');
  }

  function choose(f) {
    showErr('');
    status.textContent = '';
    if (!f) return;
    if (!TYPES.includes(f.type)) return showErr('Choose a PNG, JPEG, WebP or GIF image.');
    if (f.size > MAX) return showErr('That file is too large. The most is 5 MB.');
    clearPending();
    file = f;
    blobURL = URL.createObjectURL(f);
    preview.src = blobURL;
    fileName.textContent = f.name;
    pending.hidden = false;
    save.focus();
  }

  input.addEventListener('change', () => choose(input.files[0]));
  for (const t of ['dragenter', 'dragover']) {
    drop.addEventListener(t, (e) => {
      e.preventDefault();
      drop.setAttribute('data-state', 'over');
    });
  }
  for (const t of ['dragleave', 'drop']) drop.addEventListener(t, () => drop.removeAttribute('data-state'));
  drop.addEventListener('drop', (e) => {
    e.preventDefault();
    choose(e.dataTransfer?.files?.[0]);
  });
  cancel.addEventListener('click', () => {
    clearPending();
    showErr('');
  });

  save.addEventListener('click', async () => {
    if (!file) return;
    save.disabled = true;
    status.textContent = 'uploading…';
    showErr('');
    try {
      // The body is the image itself; the server sniffs the real type.
      const res = await fetch('/api/me/avatar', {
        method: 'POST',
        credentials: 'same-origin',
        headers: { Accept: 'application/json', 'Content-Type': 'application/octet-stream' },
        body: file,
      });
      const data = await res.json().catch(() => ({}));
      if (!res.ok) throw new Error(data.error || `The server answered ${res.status}.`);
      clearPending();
      paint(data.avatar);
      status.textContent = 'saved';
      done('Profile picture saved', 'It shows on boards the next time they open.');
    } catch (x) {
      status.textContent = '';
      showErr(x instanceof Error ? x.message : String(x));
    } finally {
      save.disabled = false;
    }
  });

  remove.addEventListener('click', async () => {
    remove.disabled = true;
    try {
      await api('DELETE', '/api/me/avatar');
      paint(null);
      status.textContent = 'removed';
      done('Profile picture removed', 'You show as initials again.');
    } catch (x) {
      fail('Could not remove it', x);
    } finally {
      remove.disabled = false;
    }
  });

  api('GET', '/api/me/avatar')
    .then((s) => {
      name = s.name || '';
      paint(s.avatar);
    })
    .catch((x) => showErr(x.message));
}
