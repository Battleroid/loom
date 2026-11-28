// The library page (templates/library/library.html): "Place on a board…"
// opens the board picker and goes to that board with #library-place={id},
// where the canvas copies the item in at the middle of the view; Delete asks
// first, then removes the row. app.js has already run pbInit (the filter
// form's AutoSubmit, menus, dialogs).
import { pbConfirm } from '/static/vendor/patchbay/patchbay.mjs';
import { api, done, fail } from './lib.js';

const dlg = document.getElementById('library-place-dialog');
const sub = dlg?.querySelector('[data-library-place-sub]');
const subText = sub?.textContent ?? '';
let placing = null; // the item id the picker is for

document.addEventListener('click', (e) => {
  const t = e.target instanceof Element ? e.target : null;
  const row = t?.closest('[data-library-item]');
  if (!row) return;
  if (t.closest('[data-item-place]')) {
    placing = row.dataset.itemId;
    if (sub) sub.textContent = `“${row.dataset.itemTitle}” is copied onto the board, in the middle of the view. It stays in your library too.`;
    dlg.returnValue = '';
    dlg.showModal();
    dlg.querySelector('[data-library-place-board]')?.focus();
  } else if (t.closest('[data-item-delete]')) {
    void remove(row);
  }
});

dlg?.addEventListener('close', () => {
  const id = placing;
  placing = null;
  if (sub) sub.textContent = subText;
  if (!id || dlg.returnValue !== 'place') return;
  const board = dlg.querySelector('[data-library-place-board]').value;
  if (!board) return;
  location.assign(`/b/${encodeURIComponent(board)}#library-place=${encodeURIComponent(id)}`);
});

async function remove(row) {
  const name = row.dataset.itemTitle;
  const boards = Number(row.dataset.itemBoards) || 0;
  const ok = await pbConfirm({
    title: `Delete “${name}” from your library?`,
    body: boards
      ? 'The copies you placed on boards stay where they are. Only your library’s copy goes.'
      : 'Its saved copy goes for good. This can’t be undone.',
    confirm: 'Delete',
    danger: true,
  });
  if (!ok) return;
  try {
    await api('DELETE', `/api/library/items/${encodeURIComponent(row.dataset.itemId)}`);
    const list = row.parentElement;
    row.remove();
    done('Deleted', name);
    if (list && !list.querySelector('[data-library-item]')) location.reload();
  } catch (e) {
    fail('Not deleted', e);
  }
}
