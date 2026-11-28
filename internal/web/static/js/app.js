// Page glue for the template-owned DOM. It binds the Patchbay kit's hooks,
// closes a dialog from its [data-dialog-close] buttons (type=button, so
// Enter in a field submits the form's one submit button, never Cancel),
// closes a row or user menu once one of its items is used, and, on the
// projects page, sends the create forms with fetch so an error shows as a
// toast instead of a JSON page.
//
// On the board page pbInit runs on #board-chrome only: #canvas-root belongs
// to the canvas bundle, and the kit must never bind inside it.
import pbInit, { pbToast } from '/static/vendor/patchbay/patchbay.mjs';
import './avatar.js'; // initials when an avatar picture fails to load

const chrome = document.getElementById('board-chrome');

if (chrome) {
  pbInit(chrome);
} else {
  pbInit(document);
  document.addEventListener('submit', onApiSubmit);
  document.addEventListener('click', onClick);
  document.addEventListener('pb:show', onDialogShow, true);
}

function onClick(e) {
  const t = e.target instanceof Element ? e.target : null;
  const close = t?.closest('[data-dialog-close]');
  if (close) {
    close.closest('dialog')?.close('cancel');
    return;
  }
  // An item that opens a dialog or confirms leaves its menu behind; close it.
  const item = t?.closest('[role=menu][popover] .pb-menu__item');
  if (item && !item.closest('form')) item.closest('[popover]').hidePopover?.();
}

// A create dialog opens empty, with its name field focused.
function onDialogShow(e) {
  const form = e.target instanceof HTMLDialogElement ? e.target.querySelector('form[data-api]') : null;
  if (!form) return;
  form.reset();
  form.querySelector('input:not([type=hidden])')?.focus();
}

async function onApiSubmit(e) {
  const form = e.target;
  if (!(form instanceof HTMLFormElement) || !form.matches('form[data-api]') || e.defaultPrevented) return;
  e.preventDefault();
  const button = e.submitter || form.querySelector('button[type=submit]');
  if (button) button.disabled = true;
  try {
    const res = await fetch(form.action, {
      method: 'POST',
      body: new URLSearchParams(new FormData(form)),
      headers: { Accept: 'application/json' },
      credentials: 'same-origin',
    });
    const data = await res.json().catch(() => ({}));
    if (!res.ok) {
      pbToast({ title: 'Not saved', body: data.error || `The server answered ${res.status}.`, status: 'down' });
      return;
    }
    // A new board lands in its project; a new project is its own anchor.
    const project = data.projectId || data.id;
    history.replaceState(null, '', project ? `/#p-${project}` : '/');
    location.reload();
  } catch {
    pbToast({ title: 'Not saved', body: 'The server could not be reached.', status: 'down' });
  } finally {
    if (button) button.disabled = false;
  }
}
