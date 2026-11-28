// Page glue for the template-owned DOM. It binds the Patchbay kit's hooks
// and, on the projects page, sends the create forms with fetch so an error
// shows as a toast instead of a JSON page.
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
}

async function onApiSubmit(e) {
  const form = e.target;
  if (!(form instanceof HTMLFormElement) || !form.matches('form[data-api]') || e.defaultPrevented) return;
  e.preventDefault();
  const button = form.querySelector('button[type=submit]');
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
