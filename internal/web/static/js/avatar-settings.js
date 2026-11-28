// Settings, profile picture (templates/_partials/avatar-settings.html):
// GET/POST/DELETE /api/me/avatar. The large avatar is the whole interface:
// click it (or the button) to pick a file, or drop one on it. The pick previews
// in the avatar itself, cropped to the square the server will make, until
// Save photo or Cancel. The server sniffs, crops and re-encodes it; nothing
// here is trusted.
import pbInit, { pbToast } from '/static/vendor/patchbay/patchbay.mjs';
import { api, done, fail } from './lib.js';

const MAX = 5 << 20;
const TYPES = ['image/png', 'image/jpeg', 'image/webp', 'image/gif'];

const root = document.querySelector('[data-avatar-settings]');
if (root) init(root);

function init(root) {
  const $ = (s) => root.querySelector(`[${s}]`);
  const stage = $('data-avatar-drop');
  const frame = $('data-avatar-frame');
  const input = $('data-avatar-input');
  const idle = $('data-avatar-idle');
  const pending = $('data-avatar-pending');
  const pickLabel = $('data-avatar-pick-label');
  const save = $('data-avatar-save');
  const cancel = $('data-avatar-cancel');
  const remove = $('data-avatar-remove');
  const err = $('data-avatar-error');
  const errText = $('data-avatar-error-text');
  const status = $('data-avatar-status');
  let now = $('data-avatar-now');
  let name = '';
  let current = null; // what the server has: {url256, ...} or null
  let file = null;
  let blobURL = '';
  let depth = 0; // dragenter/leave pairs, so children do not flicker the highlight

  const setState = (s) => stage.setAttribute('data-state', s);
  const showErr = (msg) => {
    errText.textContent = msg || '';
    err.hidden = !msg;
  };

  // The kit binds an avatar once, so every change is a fresh element.
  function paint(src) {
    const el = document.createElement('span');
    el.className = now.className;
    el.setAttribute('data-avatar', '');
    el.setAttribute('data-avatar-now', '');
    el.setAttribute('data-name', name);
    if (src) {
      const img = document.createElement('img');
      img.alt = '';
      img.src = src;
      // The picture is gone or unreadable: initials, unless it is a preview.
      img.addEventListener('error', () => {
        if (img.isConnected && !file) paint('');
      });
      el.append(img);
    }
    now.replaceWith(el);
    now = el;
    pbInit(el);
  }

  function refresh() {
    paint(current ? current.url256 : '');
    pickLabel.textContent = current ? 'Change photo' : 'Upload photo';
    remove.hidden = !current;
  }

  function clearPick() {
    file = null;
    input.value = '';
    if (blobURL) URL.revokeObjectURL(blobURL);
    blobURL = '';
    idle.hidden = false;
    pending.hidden = true;
    setState('idle');
  }

  function choose(f) {
    showErr('');
    status.textContent = '';
    if (!f) return;
    if (!TYPES.includes(f.type)) return showErr('Choose a PNG, JPEG, WebP or GIF image.');
    if (f.size > MAX) return showErr('That file is too large. The most is 5 MB.');
    if (blobURL) URL.revokeObjectURL(blobURL);
    file = f;
    blobURL = URL.createObjectURL(f);
    paint(blobURL); // the avatar is the preview
    idle.hidden = true;
    pending.hidden = false;
    setState('picked');
    status.textContent = 'Preview ready. Save photo or Cancel.';
    save.focus();
  }

  const open = () => {
    if (stage.getAttribute('data-state') !== 'saving') input.click();
  };
  for (const b of root.querySelectorAll('[data-avatar-pick]')) b.addEventListener('click', open);
  frame.addEventListener('click', open);
  input.addEventListener('change', () => choose(input.files[0]));

  // Drop on the avatar's panel; the highlight shows on the avatar.
  const dragging = (e) => [...(e.dataTransfer?.types || [])].includes('Files');
  stage.addEventListener('dragenter', (e) => {
    if (!dragging(e) || stage.getAttribute('data-state') === 'saving') return;
    e.preventDefault();
    depth++;
    stage.dataset.prev = stage.dataset.prev || stage.getAttribute('data-state');
    setState('over');
  });
  stage.addEventListener('dragover', (e) => {
    if (dragging(e)) e.preventDefault();
  });
  const leave = () => {
    if (stage.getAttribute('data-state') !== 'over') return;
    setState(stage.dataset.prev || 'idle');
    delete stage.dataset.prev;
  };
  stage.addEventListener('dragleave', () => {
    if (--depth <= 0) {
      depth = 0;
      leave();
    }
  });
  stage.addEventListener('drop', (e) => {
    if (!dragging(e)) return;
    e.preventDefault();
    depth = 0;
    leave();
    choose(e.dataTransfer.files[0]);
  });

  cancel.addEventListener('click', () => {
    clearPick();
    showErr('');
    status.textContent = '';
    refresh();
  });

  save.addEventListener('click', async () => {
    if (!file) return;
    setState('saving');
    save.disabled = cancel.disabled = true;
    stage.setAttribute('aria-busy', 'true');
    status.textContent = 'Saving…';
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
      current = data.avatar;
      clearPick();
      refresh();
      status.textContent = 'Profile picture updated';
      done('Profile picture updated', 'It shows on boards the next time they open.');
    } catch (x) {
      setState('picked');
      status.textContent = '';
      showErr(x instanceof Error ? x.message : String(x));
    } finally {
      save.disabled = cancel.disabled = false;
      stage.removeAttribute('aria-busy');
    }
  });

  remove.addEventListener('click', async () => {
    remove.disabled = true;
    showErr('');
    try {
      await api('DELETE', '/api/me/avatar');
      current = null;
      refresh();
      status.textContent = 'Profile picture removed';
      pbToast({ title: 'Profile picture removed', body: 'You show as initials again.', status: 'ok' });
    } catch (x) {
      fail('Could not remove it', x);
    } finally {
      remove.disabled = false;
    }
  });

  api('GET', '/api/me/avatar')
    .then((s) => {
      name = s.name || '';
      $('data-avatar-name').textContent = name;
      $('data-avatar-user').textContent = s.username ? `@${s.username}` : '';
      current = s.avatar;
      refresh();
    })
    .catch((x) => showErr(x.message));
}
