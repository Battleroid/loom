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

  // Email. loom keeps only a fingerprint of each link, so a link can be
  // emailed only by the page that made it: urls remembers the ones made in
  // this page load, and the server checks the token it is sent.
  const urls = new Map();
  const mailBtn = dlg.querySelector('[data-mail-open]');
  const mailForm = dlg.querySelector('[data-mail-form]');
  const mailTo = dlg.querySelector('[data-mail-to]');
  const mailNote = dlg.querySelector('[data-mail-note]');
  const mailErr = dlg.querySelector('[data-mail-err]');
  const mailSend = dlg.querySelector('[data-mail-send]');
  let mailOn = false;

  /** mailAvailable shows or hides every email option: the server says whether mail is configured. */
  function mailAvailable(on) {
    mailOn = !!on;
    for (const el of dlg.querySelectorAll('[data-mail-only]')) el.hidden = !mailOn;
    if (!mailOn) mailForm.hidden = true;
  }
  function openMail(show) {
    mailForm.hidden = !show;
    mailBtn.setAttribute('aria-expanded', String(show));
    mailErr.hidden = true;
  }
  mailBtn.addEventListener('click', () => {
    openMail(mailForm.hidden);
    if (!mailForm.hidden) mailTo.focus();
  });
  dlg.querySelector('[data-mail-cancel]').addEventListener('click', () => {
    openMail(false);
    mailBtn.focus();
  });
  mailSend.addEventListener('click', async () => {
    const to = mailTo.value.split(/[\s,;]+/).filter(Boolean);
    if (!to.length) {
      mailErr.textContent = 'Type at least one email address.';
      mailErr.hidden = false;
      mailTo.focus();
      return;
    }
    const link = urls.get(fresh.dataset.linkId);
    if (!link) return;
    mailErr.hidden = true;
    mailSend.disabled = true;
    try {
      const res = await api('POST', `${base}/links/${encodeURIComponent(fresh.dataset.linkId)}/email`, { token: link.token, to, note: mailNote.value });
      done(res.sent === 1 ? 'Email sent' : `${res.sent} emails sent`, 'Each person gets their own message with the link.');
      mailTo.value = '';
      mailNote.value = '';
      openMail(false);
      mailBtn.focus();
    } catch (e) {
      mailErr.textContent = e.message;
      mailErr.hidden = false;
    } finally {
      mailSend.disabled = false;
    }
  });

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
      const actions = h('span', { class: 'loom-link__actions' });
      if (mailOn && urls.has(l.id) && !l.expired) {
        const em = h('button', { type: 'button', class: 'pb-btn pb-btn--ghost pb-btn--sm', 'data-link-email': true,
          'aria-label': `Email ${l.label || l.kind + ' link'}` }, icon('mail'), 'Email');
        em.addEventListener('click', () => showLink(l.id, true));
        actions.append(em);
      }
      actions.append(revoke);
      linkList.append(h('li', { class: 'loom-link', 'data-link-row': true, 'data-link-id': l.id, 'data-link-kind': l.kind },
        h('span', { class: 'pb-badge', 'data-status': status }, h('span', { class: 'pb-icon' }), l.kind === 'edit' ? 'can edit' : 'can view'),
        h('span', { class: 'loom-link__text' },
          h('span', { class: 'loom-link__label' }, l.label || (l.kind === 'edit' ? 'Edit link' : 'View link')),
          h('span', { class: 'loom-meta' }, meta.join(' · '))),
        actions));
    }
  }

  /** showLink puts a link made in this page load back in the "new link" panel, optionally with the email form open. */
  function showLink(id, withMail) {
    fresh.dataset.linkId = id;
    url.value = urls.get(id).url;
    fresh.hidden = false;
    openMail(withMail && mailOn);
    if (withMail && mailOn) mailTo.focus();
    else {
      url.focus();
      url.select();
    }
  }

  async function loadLinks() {
    try {
      const res = await api('GET', `${base}/links`);
      mailAvailable(res.mail);
      renderLinks(res.links);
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
      urls.delete(l.id);
      if (fresh.dataset.linkId === l.id) {
        fresh.hidden = true;
        url.value = '';
        openMail(false);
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
      urls.set(res.link.id, { url: res.url, token: res.url.slice(res.url.lastIndexOf('/') + 1) });
      showLink(res.link.id, false);
      label.value = '';
      await loadLinks();
    } catch (e) {
      fail('No link made', e);
    } finally {
      make.disabled = false;
    }
  });

  dlg.addEventListener('pb:show', () => {
    // Links made earlier in this page load stay in urls (their rows offer Email), but the panel starts empty.
    fresh.hidden = true;
    url.value = '';
    openMail(false);
    people.load();
    loadLinks();
  });
  enterClicks(dlg, (input) => (input === label ? make : input === mailTo ? mailSend : null));
  pbInit(dlg);
}
