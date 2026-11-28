// Export and import on the projects page (M6, internal/exportimport). Export checks first
// (GET …/export?check=1, so errors become a toast), then downloads through a plain link, so the
// browser streams the zip to disk instead of holding it in memory. Import sends the zip itself as
// the body with XHR, for upload progress.
import { pbNoticeInto } from '/static/vendor/patchbay/patchbay.mjs';
import { api, done, fail, h, icon, roleWord } from './lib.js';

const exportDlg = document.getElementById('export-dialog');
const importDlg = document.getElementById('import-dialog');
let exporting = null; // {id, name}

// ---- export -------------------------------------------------------------------------------

function openExport(section) {
  exporting = { id: section.dataset.projectId, name: section.dataset.projectName };
  exportDlg.querySelector('[data-export-title]').textContent = `Export “${exporting.name}”`;
  exportDlg.querySelector('[data-export-notice]').replaceChildren();
  exportDlg.showModal();
}

async function download() {
  const btn = exportDlg.querySelector('[data-export-download]');
  const perms = exportDlg.querySelector('[data-export-perms]').checked;
  const url = `/api/projects/${encodeURIComponent(exporting.id)}/export${perms ? '?include=permissions' : ''}`;
  btn.disabled = true;
  try {
    await api('GET', url + (perms ? '&' : '?') + 'check=1');
    const a = h('a', { href: url, download: '', hidden: true });
    document.body.append(a);
    a.click();
    a.remove();
    exportDlg.close();
    done('Export started', `“${exporting.name}” is downloading as a zip.`);
  } catch (e) {
    pbNoticeInto(exportDlg.querySelector('[data-export-notice]'), { variant: 'down', title: 'Not exported', body: e.message });
    fail('Not exported', e);
  } finally {
    btn.disabled = false;
  }
}

exportDlg?.querySelector('[data-export-download]').addEventListener('click', download);

// ---- import -------------------------------------------------------------------------------

const drop = importDlg?.querySelector('[data-import-drop]');
const input = importDlg?.querySelector('[data-import-input]');
const result = importDlg?.querySelector('[data-import-result]');
const progress = importDlg?.querySelector('[data-import-progress]');
let busy = false;
let imported = false; // the list behind the dialog is out of date

function setProgress(label, frac) {
  progress.hidden = false;
  progress.querySelector('[data-import-progress-label]').textContent = label;
  const bar = progress.querySelector('[data-import-progress-bar]');
  const value = progress.querySelector('[data-import-progress-value]');
  if (frac === null) {
    bar.removeAttribute('value');
    value.textContent = 'working';
  } else {
    bar.value = frac;
    value.textContent = frac >= 1 ? 'done' : `${Math.round(frac * 100)}%`;
  }
}

function send(file) {
  const addMembers = importDlg.querySelector('[data-import-members]').checked;
  return new Promise((resolve, reject) => {
    const xhr = new XMLHttpRequest();
    xhr.open('POST', `/api/import${addMembers ? '?addMembers=1' : ''}`);
    xhr.setRequestHeader('Accept', 'application/json');
    xhr.setRequestHeader('Content-Type', 'application/zip');
    xhr.responseType = 'json';
    xhr.upload.addEventListener('progress', (e) => {
      if (e.lengthComputable) setProgress('Uploading', e.loaded / e.total);
    });
    xhr.upload.addEventListener('load', () => setProgress('Checking and rebuilding the boards', null));
    xhr.addEventListener('load', () => {
      const data = xhr.response || {};
      if (xhr.status === 201) resolve(data);
      else reject(new Error(data.error || `The server answered ${xhr.status}.`));
    });
    xhr.addEventListener('error', () => reject(new Error('The server could not be reached.')));
    xhr.send(file);
  });
}

function showResult(res) {
  const body = h('span', {},
    `“${res.project.name}” has ${res.boards.length} ${res.boards.length === 1 ? 'board' : 'boards'}`,
    res.media ? `, ${res.media} media` : '',
    res.unfurls ? `, ${res.unfurls} link ${res.unfurls === 1 ? 'preview' : 'previews'}` : '', '.',
    res.authors.unmatched ? ` ${res.authors.unmatched} ${res.authors.unmatched === 1 ? 'author has' : 'authors have'} no account here and ${res.authors.unmatched === 1 ? 'shows' : 'show'} as imported.` : '');
  if (res.boards.length) {
    body.append(h('span', { class: 'loom-import__boards' }, res.boards.map((b) =>
      h('a', { class: 'pb-btn pb-btn--sm', href: b.url, 'data-import-board': true, 'data-board-id': b.id }, icon('grid'), b.name))));
  }
  const n = pbNoticeInto(result, {
    variant: 'ok', title: 'Imported', body,
    actions: [{ label: 'Open project', onClick: () => openProject(res.project.id) }],
  });
  n.setAttribute('data-import-done', '');
  n.dataset.projectId = res.project.id;
  if (res.members.length) {
    const added = res.members.filter((m) => m.added).length;
    const list = h('span', { class: 'loom-import__people', role: 'list' }, res.members.map((m) => {
      const where = m.board ? `on board ${res.boards.find((b) => b.id === m.board)?.name ?? ''}` : 'on the project';
      const state = m.added ? 'added' : m.local ? (m.local.matchedBy === 'email' ? `@${m.local.username} here` : `@${m.local.username} here, same username only`) : 'invite manually';
      return h('span', { role: 'listitem', 'data-import-member': true, 'data-username': m.username },
        h('span', {}, h('span', { class: 'pb-person__name' }, m.displayName || m.username), ` ${roleWord(m.role)} ${where}`),
        h('span', { class: 'pb-item__meta' }, state));
    }));
    pbNoticeInto(result, {
      append: true, variant: 'info', title: added ? `${added} of ${res.members.length} members added` : 'Members of the export',
      body: h('span', {}, added ? 'The rest have no account here.' : 'Nobody was added. Add the people you want from Members once the project is open.', list),
    });
  }
  if (res.links.length) {
    pbNoticeInto(result, { append: true, variant: 'info', title: `${res.links.length} share ${res.links.length === 1 ? 'link was' : 'links were'} not carried over`, body: 'Link addresses only work on the server that made them. Make new ones from the board’s Share button.' });
  }
}

function openProject(id) {
  location.hash = `p-${id}`;
  location.reload();
}

async function start(file) {
  if (busy || !file) return;
  if (!/\.zip$/i.test(file.name) && file.type !== 'application/zip') {
    drop.dataset.state = 'error';
    importDlg.querySelector('[data-import-drop-hint]').textContent = 'That is not a .zip. Choose the file Export made.';
    return;
  }
  busy = true;
  delete drop.dataset.state;
  result.replaceChildren();
  setProgress('Uploading', 0);
  try {
    const res = await send(file);
    imported = true;
    setProgress('Imported', 1);
    showResult(res);
    done('Project imported', res.project.name);
  } catch (e) {
    progress.hidden = true;
    pbNoticeInto(result, { variant: 'down', title: 'Not imported', body: e.message });
    fail('Not imported', e);
  } finally {
    busy = false;
    input.value = '';
  }
}

function resetImport() {
  result.replaceChildren();
  progress.hidden = true;
  delete drop.dataset.state;
  importDlg.querySelector('[data-import-drop-title]').textContent = 'Drop a loom export here';
  importDlg.querySelector('[data-import-drop-hint]').replaceChildren('The .zip that Export makes, from this loom or another. Or ', h('u', {}, 'browse'), '.');
}

if (importDlg) {
  input.addEventListener('change', () => start(input.files[0]));
  drop.addEventListener('dragover', (e) => {
    e.preventDefault();
    drop.dataset.state = 'over';
    importDlg.querySelector('[data-import-drop-title]').textContent = 'Release to import';
  });
  drop.addEventListener('dragleave', () => {
    if (drop.dataset.state === 'over') delete drop.dataset.state;
    importDlg.querySelector('[data-import-drop-title]').textContent = 'Drop a loom export here';
  });
  drop.addEventListener('drop', (e) => {
    e.preventDefault();
    importDlg.querySelector('[data-import-drop-title]').textContent = 'Drop a loom export here';
    start(e.dataTransfer?.files[0]);
  });
  importDlg.addEventListener('cancel', (e) => {
    if (busy) e.preventDefault();
  });
  importDlg.querySelector('form').addEventListener('submit', (e) => {
    if (busy) e.preventDefault();
  });
  importDlg.addEventListener('close', () => {
    if (imported) location.reload();
  });
}

document.addEventListener('click', (e) => {
  const t = e.target instanceof Element ? e.target.closest('button') : null;
  if (!t) return;
  if (t.matches('[data-project-export]')) openExport(t.closest('[data-project-id]'));
  else if (t.matches('[data-import-open]')) {
    resetImport();
    importDlg.showModal();
  }
});
