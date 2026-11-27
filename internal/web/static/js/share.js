// The board page's share dialog (#share-dialog, inside #board-chrome, so
// app.js has already run pbInit on it). Owners see it; it lists members
// and links and talks to /api/boards/{id}/members and /links
// (docs/contracts.md, "Members and links API").
import { pbConfirm, pbInit } from '/static/vendor/patchbay/patchbay.mjs';
import { api, done, enterClicks, fail, h, icon, membersSection, roleWord, when } from './lib.js';

const dlg = document.getElementById('share-dialog');
if (dlg) setup(dlg);

function setup(dlg) {
  const board = dlg.dataset.boardId;
  const base = `/api/boards/${encodeURIComponent(board)}`;
  const form = dlg.querySelector('form');

  // The dialog's form uses method=dialog for Close and Done; Enter in a
  // field must not close it.
  form.addEventListener('submit', (e) => {
    if (!e.submitter || !e.submitter.value) e.preventDefault();
  });

  const people = membersSection(dlg, `${base}/members`, {
    what: 'this board',
    canRemove: (m) => !!m.boardRole, // a role through the project is changed on the project
    describe(m) {
      const bits = [`@${m.username}`];
      if (m.owner) bits.push('project owner');
      else if (m.projectRole && m.boardRole) bits.push(`${roleWord(m.projectRole)} through the project`);
      else if (m.projectRole) bits.push(`through the project`);
      if (m.viaLink) bits.push('joined with an edit link');
      return bits.join(' · ');
    },
  });

  const linkList = dlg.querySelector('[data-links]');
  const kind = dlg.querySelector('select[data-link-kind]');
  const label = dlg.querySelector('[data-link-label]');
  const make = dlg.querySelector('[data-link-create]');
  const fresh = dlg.querySelector('[data-link-new]');
  const url = dlg.querySelector('[data-link-url]');

  function renderLinks(links) {
    linkList.replaceChildren();
    linkList.removeAttribute('aria-busy');
    if (!links.length) {
      linkList.append(h('li', { class: 'loom-quiet' }, 'No links yet.'));
      return;
    }
    for (const l of links) {
      const status = l.expired ? 'warn' : l.kind === 'edit' ? 'maint' : 'info';
      const meta = [];
      if (l.expired) meta.push(`expired ${when(l.expiresAt)}`);
      else if (l.expiresAt) meta.push(`expires ${when(l.expiresAt)}`);
      else meta.push('never expires');
      meta.push(l.uses === 1 ? 'opened once' : `opened ${l.uses} times`);
      if (l.kind === 'edit' && l.members) meta.push(l.members === 1 ? '1 person joined' : `${l.members} people joined`);
      const revoke = h('button', { type: 'button', class: 'pb-btn pb-btn--ghost pb-btn--sm pb-btn--danger', 'data-link-revoke': true,
        'aria-label': `Revoke ${l.label || l.kind + ' link'}` }, icon('trash'), 'Revoke');
      revoke.addEventListener('click', () => revokeLink(l));
      linkList.append(h('li', { class: 'loom-link', 'data-link-row': true, 'data-link-id': l.id, 'data-link-kind': l.kind },
        h('span', { class: 'pb-badge', 'data-status': status }, h('span', { class: 'pb-icon' }), l.kind === 'edit' ? 'can edit' : 'can view'),
        h('span', { class: 'loom-link__text' },
          h('span', { class: 'loom-link__label' }, l.label || (l.kind === 'edit' ? 'Edit link' : 'View link')),
          h('span', { class: 'loom-meta' }, meta.join(' · '))),
        revoke));
    }
  }

  async function loadLinks() {
    try {
      renderLinks((await api('GET', `${base}/links`)).links);
    } catch (e) {
      linkList.replaceChildren(h('li', { class: 'loom-quiet' }, e.message));
    }
  }

  async function revokeLink(l) {
    const edit = l.kind === 'edit';
    const ok = await pbConfirm({
      title: 'Revoke this link?',
      body: edit
        ? 'It stops working. People who joined with it lose the editor role it gave them, and their open boards reconnect. This can’t be undone; you can make a new link.'
        : 'It stops working, and anyone viewing the board through it is shut out now. This can’t be undone; you can make a new link.',
      confirm: 'Revoke link', danger: true, container: dlg,
    });
    if (!ok) return;
    try {
      await api('DELETE', `${base}/links/${encodeURIComponent(l.id)}`);
      if (fresh.dataset.linkId === l.id) {
        fresh.hidden = true;
        url.value = '';
      }
      done('Link revoked');
      await Promise.all([loadLinks(), people.load()]);
    } catch (e) {
      fail('Not revoked', e);
    }
  }

  make.addEventListener('click', async () => {
    const exp = dlg.querySelector('[data-link-exp] input:checked');
    make.disabled = true;
    try {
      const res = await api('POST', `${base}/links`, { kind: kind.value, label: label.value, expiresIn: Number(exp ? exp.value : 0) });
      url.value = res.url;
      fresh.dataset.linkId = res.link.id;
      fresh.hidden = false;
      label.value = '';
      url.focus();
      url.select();
      await loadLinks();
    } catch (e) {
      fail('No link made', e);
    } finally {
      make.disabled = false;
    }
  });

  dlg.addEventListener('pb:show', () => {
    fresh.hidden = true;
    url.value = '';
    people.load();
    loadLinks();
  });
  enterClicks(dlg, (input) => (input === label ? make : null));
  pbInit(dlg);
}
