// Settings, profile picture: answers the kit AvatarEditor's pb:avatar events
// (templates/_partials/avatar-settings.html) with /api/me/avatar. The kit
// crops, re-encodes and toasts; this only talks to the server and settles each
// event with pb:saved {url} or pb:error {message}. The server sniffs, crops
// and re-encodes whatever it gets, at 256 and 64 px.
//
// Undo after Remove: the server keeps no original, so before the DELETE this
// fetches the 256 px picture it was showing and keeps the bytes in memory. A
// restore uploads them again as a new picture (same pixels, a new hash). If
// they could not be fetched, or the page was reloaded, Undo says so.
import { api } from './lib.js';

const field = document.querySelector('[data-avatar-edit]');
if (field) {
  let kept = null; // the picture before the last Remove, for Undo

  const settle = (type, detail) => field.dispatchEvent(new CustomEvent(type, { detail }));

  async function upload(blob) {
    let res;
    try {
      // The body is the image itself; the server ignores the Content-Type.
      res = await fetch('/api/me/avatar', {
        method: 'POST',
        credentials: 'same-origin',
        headers: { Accept: 'application/json', 'Content-Type': 'application/octet-stream' },
        body: blob,
      });
    } catch {
      throw new Error('The server could not be reached.');
    }
    const data = await res.json().catch(() => ({}));
    if (!res.ok) throw new Error(data.error || `The server answered ${res.status}.`);
    return data.avatar.url256;
  }

  async function current() {
    const img = field.querySelector('.pb-avatar > img');
    const src = img && img.getAttribute('src');
    if (!src || !src.startsWith('/avatars/')) return null;
    try {
      const res = await fetch(src, { credentials: 'same-origin' });
      return res.ok ? await res.blob() : null;
    } catch {
      return null;
    }
  }

  field.addEventListener('pb:avatar', async (e) => {
    const d = e.detail || {};
    try {
      if (d.action === 'save') {
        const url = await upload(d.blob);
        kept = null;
        settle('pb:saved', { url });
      } else if (d.action === 'remove') {
        const before = await current();
        await api('DELETE', '/api/me/avatar');
        kept = before;
        settle('pb:saved', {});
      } else if (d.action === 'restore') {
        if (!kept) throw new Error('That photo can’t be put back. Upload it again.');
        const url = await upload(kept);
        kept = null;
        settle('pb:saved', { url });
      }
    } catch (x) {
      settle('pb:error', { message: x instanceof Error ? x.message : String(x) });
    }
  });
}
