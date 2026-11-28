// Small helpers the page scripts share: JSON fetches with kit toasts, and
// DOM building without innerHTML (names and labels are user text).
import { pbInit, pbConfirm, pbToast } from '/static/vendor/patchbay/patchbay.mjs';

/** api sends a same-origin JSON request and returns the parsed answer (null for 204). It throws an Error whose message is the server's sentence. */
export async function api(method, url, body) {
  const init = { method, credentials: 'same-origin', headers: { Accept: 'application/json' } };
  if (body !== undefined) {
    init.headers['Content-Type'] = 'application/json';
    init.body = JSON.stringify(body);
  }
  let res;
  try {
    res = await fetch(url, init);
  } catch {
    throw new Error('The server could not be reached.');
  }
  if (res.status === 204) return null;
  const data = await res.json().catch(() => ({}));
  if (!res.ok) throw new Error(data.error || `The server answered ${res.status}.`);
  return data;
}

/** fail shows an error toast for an action that did not happen. */
export function fail(title, err) {
  pbToast({ title, body: err instanceof Error ? err.message : String(err), status: 'down' });
}

/** done shows a short confirmation toast. */
export function done(title, body) {
  pbToast({ title, body, status: 'ok' });
}

/** h builds an element: h('li', {class: 'x', 'data-id': id}, child, 'text', …). Attribute values are set as text; false and null skip. */
export function h(tag, attrs, ...children) {
  const el = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs || {})) {
    if (v === false || v === null || v === undefined) continue;
    if (k === 'class') el.className = v;
    else if (k === 'text') el.textContent = v;
    else el.setAttribute(k, v === true ? '' : String(v));
  }
  for (const c of children.flat()) {
    if (c === null || c === undefined || c === false) continue;
    el.append(c instanceof Node ? c : document.createTextNode(String(c)));
  }
  return el;
}

export const icon = (name) => h('span', { class: `pb-icon pb-icon--${name}`, 'aria-hidden': 'true' });

const ROLE_WORDS = { viewer: 'can view', editor: 'can edit', owner: 'owner' };
export const roleWord = (r) => ROLE_WORDS[r] || r;

/** roleSelect is a small kit Select of the three roles. */
export function roleSelect(value, label, attrs) {
  const sel = h('select', { 'aria-label': label, ...attrs },
    ...['viewer', 'editor', 'owner'].map((r) => h('option', { value: r, selected: r === value }, roleWord(r))));
  return [h('span', { class: 'pb-select pb-select--sm' }, sel), sel];
}

/** when formats a timestamp as a short local date and time. */
export function when(iso) {
  if (!iso) return '';
  const d = new Date(iso);
  return d.toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short' });
}

/** person is the kit Person: an avatar (a picture when avatar is a URL, else initials) with a name and a meta line. */
export function person(name, meta, avatar) {
  return h('div', { class: 'pb-person' },
    h('span', { class: 'pb-avatar pb-avatar--sm', 'data-avatar': true, 'data-name': name },
      avatar ? h('img', { src: avatar, alt: '', 'data-avatar-img': true }) : null),
    h('span', {}, h('span', { class: 'pb-person__name' }, name), meta ? h('span', { class: 'pb-person__meta' }, meta) : null));
}

/**
 * members wires a kit ShareDialog-style people section: a list of members with role selects and remove buttons,
 * an add row with a user picker (kit Combobox, filled from /api/users), and an error line. base is the members
 * API ("/api/boards/{id}/members" or "/api/projects/{p}/members"); describe(m) returns the meta line.
 */
export function membersSection(root, base, { describe, what, canRemove }) {
  const B = () => (typeof base === 'function' ? base() : base);
  const list = root.querySelector('[data-members]');
  const err = root.querySelector('[data-member-err]');
  const picker = root.querySelector('[data-member-picker]');
  const roleIn = root.querySelector('[data-member-add-role]');
  const addBtn = root.querySelector('[data-member-add-btn]');
  let input = root.querySelector('[data-member-add]');
  let pickerBuilt = false;

  const showErr = (msg) => {
    err.textContent = msg || '';
    err.hidden = !msg;
  };

  function render(members) {
    list.replaceChildren();
    list.removeAttribute('aria-busy');
    for (const m of members) {
      const name = m.name || m.username;
      const li = h('li', { 'data-member-row': true, 'data-user-id': m.id, 'data-username': m.username, 'data-role': m.role });
      li.append(person(name, describe(m), m.avatar));
      if (m.owner) {
        li.append(h('span', { class: 'pb-item__meta' }, 'owner'), h('span'));
      } else {
        const [wrap, sel] = roleSelect(m.role, `Role for ${name}`, { 'data-member-role': true });
        sel.addEventListener('change', () => change(m, sel));
        li.append(wrap);
        const removable = canRemove ? canRemove(m) : true;
        if (removable) {
          const rm = h('button', { type: 'button', class: 'pb-btn pb-btn--ghost pb-btn--icon pb-btn--sm', 'data-member-remove': true, 'aria-label': `Remove ${name}` }, icon('close'));
          rm.addEventListener('click', () => remove(m, name));
          li.append(rm);
        } else {
          li.append(h('span'));
        }
      }
      list.append(li);
    }
    pbInit(list);
  }

  async function load() {
    try {
      render((await api('GET', B())).members);
    } catch (e) {
      list.replaceChildren(h('li', { class: 'loom-quiet' }, e.message));
    }
    if (!pickerBuilt) buildPicker();
  }

  async function change(m, sel) {
    try {
      const members = (await api('PUT', `${B()}/${encodeURIComponent(m.id)}`, { role: sel.value })).members;
      render(members);
      // Say what is true now: a role through the project can be higher than the one just set here.
      const now = members.find((x) => x.id === m.id);
      const name = m.name || m.username;
      if (now && now.role !== sel.value) done('Role set', `${name} still ${roleWord(now.role)} through the project.`);
      else done('Role changed', `${name} ${roleWord(sel.value)} now.`);
    } catch (e) {
      sel.value = m.role;
      fail('Role not changed', e);
    }
  }

  async function remove(m, name) {
    const ok = await pbConfirm({
      title: `Remove ${name}?`,
      body: `They lose the role they have on ${what}. If they have it open, it closes for them. You can add them again.`,
      confirm: 'Remove', danger: true, container: root.closest('dialog') || document.body,
    });
    if (!ok) return;
    try {
      render((await api('DELETE', `${B()}/${encodeURIComponent(m.id)}`)).members);
    } catch (e) {
      fail('Not removed', e);
    }
  }

  async function add() {
    const who = input.value.trim();
    if (!who) {
      showErr('Type a username or an email address.');
      input.focus();
      return;
    }
    showErr('');
    addBtn.disabled = true;
    // A "Notify them by email" checkbox (shown only while mail is on) rides along.
    const notify = root.querySelector('[data-member-notify]');
    const body = { user: who, role: roleIn.value };
    if (notify && !notify.closest('[hidden]') && notify.checked) body.notify = true;
    try {
      const res = await api('POST', B(), body);
      render(res.members);
      if (res.notifyError) fail('Not emailed', res.notifyError);
      input.value = '';
      input.focus();
    } catch (e) {
      showErr(e.message);
    } finally {
      addBtn.disabled = false;
    }
  }

  // The picker is a kit Combobox of the instance's users. pbCombo reads its
  // options when it binds, so it is built once the list has arrived.
  async function buildPicker() {
    pickerBuilt = true;
    let users = [];
    try {
      users = (await api('GET', '/api/users')).users;
    } catch {
      return; // typing a name or address still works
    }
    const lb = h('ul', { class: 'pb-listbox', role: 'listbox', hidden: true, 'aria-label': 'People' },
      ...users.map((u) => h('li', { class: 'pb-option', role: 'option', 'data-value': u.username },
        icon('user'), u.username, u.name !== u.username ? h('span', { class: 'pb-option__meta' }, u.name) : null)),
      h('li', { class: 'pb-option pb-option--empty', hidden: true }, 'No one by that name. An email address works too.'));
    const next = h('input', { role: 'combobox', 'aria-expanded': 'false', 'aria-autocomplete': 'list', 'data-member-add': true,
      'aria-label': input.getAttribute('aria-label'), placeholder: input.placeholder, autocomplete: 'off', value: input.value });
    const combo = h('div', { class: 'pb-combo', 'data-combo': true },
      h('span', { class: 'pb-input' }, icon('user'), next,
        h('button', { type: 'button', class: 'pb-input__btn', 'data-combo-toggle': true, tabindex: '-1', 'aria-label': 'Show people' }, icon('chevron-down'))),
      lb);
    picker.replaceChildren(combo);
    input = next;
    pbInit(picker);
    bindEnter(); // after pbCombo, so its Enter (pick an option) goes first
  }

  function bindEnter() {
    input.addEventListener('keydown', (e) => {
      // The combobox takes Enter while its list is open; otherwise Enter adds.
      if (e.key === 'Enter' && !e.defaultPrevented) {
        e.preventDefault();
        add();
      }
    });
  }

  addBtn.addEventListener('click', add);
  bindEnter();
  return { load };
}

/**
 * enterClicks fixes Enter in a form[method=dialog]: implicit submission would click the form's first submit button,
 * which is the head's Close. Enter in a text field instead clicks pick(input) (null: nothing). Fields that handle Enter
 * themselves (the member picker, an open combobox) call preventDefault first and are left alone.
 */
export function enterClicks(dlg, pick) {
  dlg.addEventListener('keydown', (e) => {
    if (e.key !== 'Enter' || e.defaultPrevented || e.isComposing) return;
    const t = e.target;
    if (!(t instanceof HTMLInputElement) || ['checkbox', 'radio', 'button', 'submit', 'reset'].includes(t.type)) return;
    e.preventDefault();
    const b = pick(t);
    if (b && !b.disabled) b.click();
  });
}
