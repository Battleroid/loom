// The board page's chrome follows the live role. The canvas writes
// #canvas-root[data-role] from every ticket it gets, so after a role change
// (close code 4012, then a fresh ticket) the attribute moves; this keeps the
// "View only" badge, the role label and the Share button in #board-chrome
// in step, without a reload (docs/contracts.md, "Test hooks").
import { h } from './lib.js';

const root = document.getElementById('canvas-root');
const chrome = document.getElementById('board-chrome');

const ROLES = new Set(['viewer', 'editor', 'owner']);

export function applyRole(chrome, role) {
  if (!ROLES.has(role)) return;
  const spacer = chrome.querySelector('.loom-chrome__spacer');
  let badge = chrome.querySelector('[data-view-only]');
  let label = chrome.querySelector('.loom-chrome__role');
  if (role === 'viewer') {
    label?.remove();
    if (!badge) {
      badge = h('span', { class: 'pb-badge loom-chrome__viewonly', 'data-status': 'info', 'data-view-only': true }, h('span', { class: 'pb-icon' }), 'View only');
      spacer.after(badge);
    }
  } else {
    badge?.remove();
    if (!label) {
      label = h('span', { class: 'loom-meta loom-chrome__role' });
      spacer.after(label);
    }
    label.textContent = role;
  }
  const share = chrome.querySelector('button[data-share-open]');
  if (share) share.hidden = role !== 'owner';
  const dlg = document.getElementById('share-dialog');
  if (dlg?.open && role !== 'owner') dlg.close('cancel');
}

if (root && chrome) {
  new MutationObserver(() => applyRole(chrome, root.dataset.role)).observe(root, { attributes: true, attributeFilter: ['data-role'] });
}
