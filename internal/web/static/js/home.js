// The projects page: rename and delete boards; rename, archive, restore and
// delete projects; project members (the same people section as the board
// share dialog); and the "Show archived" switch. app.js has already run
// pbInit on the page and wires the New project and New board dialogs.
import { pbConfirm } from '/static/vendor/patchbay/patchbay.mjs';
import { api, done, enterClicks, fail, membersSection, roleWord } from './lib.js';

const renameDlg = document.getElementById('rename-dialog');
const membersDlg = document.getElementById('members-dialog');
let renaming = null; // {kind, id, name, el}
let project = null; // the project whose members are open

function sectionOf(el) {
  const s = el.closest('[data-project-id]');
  return { id: s.dataset.projectId, name: s.dataset.projectName, el: s };
}

function openRename(kind, id, name, el) {
  renaming = { kind, id, name, el };
  renameDlg.querySelector('[data-rename-title]').textContent = kind === 'board' ? `Rename board “${name}”` : `Rename project “${name}”`;
  const input = renameDlg.querySelector('[data-rename-input]');
  input.value = name;
  renameDlg.returnValue = '';
  renameDlg.showModal();
  input.select();
}

renameDlg?.addEventListener('close', async () => {
  const r = renaming;
  renaming = null;
  if (!r || renameDlg.returnValue !== 'save') return;
  const name = renameDlg.querySelector('[data-rename-input]').value;
  const url = r.kind === 'board' ? `/api/boards/${encodeURIComponent(r.id)}` : `/api/projects/${encodeURIComponent(r.id)}`;
  try {
    const res = await api('PATCH', url, { name });
    if (r.kind === 'board') {
      r.el.dataset.boardName = res.name;
      r.el.querySelector('.loom-board__name').textContent = res.name;
      r.el.querySelector('[data-board-more]')?.setAttribute('aria-label', `More for ${res.name}`);
    } else {
      r.el.dataset.projectName = res.name;
      r.el.querySelector('.loom-project__title').textContent = res.name;
      r.el.querySelector('[data-project-more]')?.setAttribute('aria-label', `More for ${res.name}`);
    }
    done('Renamed', res.name);
  } catch (e) {
    fail('Not renamed', e);
  }
});

async function deleteBoard(item) {
  const name = item.dataset.boardName;
  const ok = await pbConfirm({
    title: `Delete “${name}”?`,
    body: 'The board, its notes and its share links stop working for everyone, and anyone who has it open is shut out. This can’t be undone from here.',
    confirm: 'Delete board', danger: true, typeToConfirm: name,
  });
  if (!ok) return;
  try {
    await api('DELETE', `/api/boards/${encodeURIComponent(item.dataset.boardId)}`);
    item.remove();
    done('Board deleted', name);
  } catch (e) {
    fail('Not deleted', e);
  }
}

// Restoring an archived project brings it and its boards back for everyone
// it was shared with; the page reloads so it shows up in the list.
async function restoreProject(item) {
  const name = item.dataset.projectName;
  try {
    await api('POST', `/api/projects/${encodeURIComponent(item.dataset.archivedProjectId)}/restore`);
    done('Project restored', name);
    location.reload();
  } catch (e) {
    fail('Not restored', e);
  }
}

async function archiveProject(p) {
  const ok = await pbConfirm({
    title: `Archive “${p.name}”?`,
    body: 'The project and all its boards leave everyone’s list and stop opening, including through share links. Anyone with a board open is shut out. You can restore it later from “Show archived”.',
    confirm: 'Archive project', danger: true,
  });
  if (!ok) return;
  try {
    await api('POST', `/api/projects/${encodeURIComponent(p.id)}/archive`);
    p.el.remove();
    done('Project archived', p.name);
  } catch (e) {
    fail('Not archived', e);
  }
}

// Deleting a project, live or archived, takes every board in it with it.
// The name must be typed; the server checks it too.
async function deleteProject(el) {
  const id = el.dataset.projectId || el.dataset.archivedProjectId;
  const name = el.dataset.projectName;
  const ok = await pbConfirm({
    title: `Delete “${name}”?`,
    body: 'Every board in it will be deleted, with its media and its share links, for everyone. Anyone with one of its boards open is shut out. This can’t be undone from here.',
    confirm: 'Delete project', danger: true, typeToConfirm: name,
  });
  if (!ok) return;
  try {
    await api('DELETE', `/api/projects/${encodeURIComponent(id)}`, { name });
    el.remove();
    done('Project deleted', name);
  } catch (e) {
    fail('Not deleted', e);
  }
}

// "Show archived" reloads the page with or without ?archived=1.
document.querySelector('[data-archived-toggle]')?.addEventListener('change', (e) => {
  location.assign(e.target.checked ? '/?archived=1#archived' : '/');
});

const people = membersDlg && membersSection(membersDlg, () => `/api/projects/${encodeURIComponent(project.id)}/members`, {
  what: 'this project and its boards',
  canRemove: (m) => !m.owner,
  describe(m) {
    return m.owner ? `@${m.username} · project owner` : `@${m.username} · ${roleWord(m.role)} on every board`;
  },
});

membersDlg?.querySelector('form').addEventListener('submit', (e) => {
  if (!e.submitter || !e.submitter.value) e.preventDefault();
});

document.addEventListener('click', (e) => {
  const t = e.target instanceof Element ? e.target.closest('button') : null;
  if (!t) return;
  if (t.matches('[data-board-rename]')) {
    const item = t.closest('[data-board-item]');
    openRename('board', item.dataset.boardId, item.dataset.boardName, item);
  } else if (t.matches('[data-board-delete]')) {
    deleteBoard(t.closest('[data-board-item]'));
  } else if (t.matches('[data-project-rename]')) {
    const p = sectionOf(t);
    openRename('project', p.id, p.name, p.el);
  } else if (t.matches('[data-project-restore]')) {
    restoreProject(t.closest('[data-archived-project-id]'));
  } else if (t.matches('[data-project-archive]')) {
    archiveProject(sectionOf(t));
  } else if (t.matches('[data-project-delete]')) {
    deleteProject(t.closest('[data-archived-project-id]') || t.closest('[data-project-id]'));
  } else if (t.matches('[data-project-members]')) {
    project = sectionOf(t);
    membersDlg.querySelector('[data-members-title]').textContent = `Members of “${project.name}”`;
    membersDlg.showModal();
    people.load();
  }
});

if (renameDlg) enterClicks(renameDlg, () => renameDlg.querySelector('[data-rename-save]'));
if (membersDlg) enterClicks(membersDlg, () => null);

// A board left a moment ago may have sent its preview as its page went (with
// keepalive): the page Back shows can predate it, from the back/forward cache
// or because it loaded first. The canvas notes those boards in this tab's
// session storage (preview/capture.ts); ask for their current preview and
// swap the cover when it changed. docs/contracts.md, "Board previews".
const SENT_KEY = 'loom:preview-sent:';

function coverImage(cover, id, hash) {
  let img = cover.querySelector('img[data-board-preview]');
  if (!img) {
    img = document.createElement('img');
    img.alt = '';
    img.width = 640;
    img.height = 400;
    img.decoding = 'async';
    img.dataset.boardPreview = '';
    cover.className = 'pb-coll__cover';
    cover.replaceChildren(img);
  }
  img.src = `/b/${encodeURIComponent(id)}/preview?v=${encodeURIComponent(hash)}`;
}

async function refreshCover(id, tries) {
  const item = [...document.querySelectorAll('[data-board-item]')].find((el) => el.dataset.boardId === id);
  const cover = item?.querySelector('.pb-coll__cover');
  if (!cover) return;
  const img = cover.querySelector('img[data-board-preview]');
  const current = img ? new URL(img.src, location.href).searchParams.get('v') : '';
  let hash = '';
  try {
    const res = await fetch(`/b/${encodeURIComponent(id)}/preview`, { method: 'HEAD', cache: 'no-cache', credentials: 'same-origin' });
    if (res.ok) hash = (res.headers.get('ETag') || '').replaceAll('"', '');
  } catch {
    /* offline: keep the cover */
  }
  if (hash && hash !== current) coverImage(cover, id, hash);
  else if (tries > 0) setTimeout(() => refreshCover(id, tries - 1), 700);
}

addEventListener('pageshow', () => {
  let keys = [];
  try {
    keys = Object.keys(sessionStorage).filter((k) => k.startsWith(SENT_KEY));
  } catch {
    return;
  }
  for (const k of keys) {
    let at = 0;
    try {
      at = Number(sessionStorage.getItem(k));
      sessionStorage.removeItem(k);
    } catch {
      /* ignore */
    }
    if (Date.now() - at < 60_000) refreshCover(k.slice(SENT_KEY.length), 4);
  }
});
