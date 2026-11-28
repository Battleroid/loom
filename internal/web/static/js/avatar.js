// Falls back to initials when a server-rendered avatar picture fails to load
// (templates/_partials/avatar.html). Image errors do not bubble, so this
// listens in the capture phase. The kit binds each avatar once, so the
// fallback is a fresh element that pbInit then fills with initials.
import pbInit from '/static/vendor/patchbay/patchbay.mjs';

document.addEventListener(
  'error',
  (e) => {
    const img = e.target;
    if (!(img instanceof HTMLImageElement) || !img.hasAttribute('data-avatar-img')) return;
    const box = img.closest('[data-avatar]');
    if (!box) return img.remove();
    const fresh = document.createElement('span');
    fresh.className = box.className;
    fresh.setAttribute('data-avatar', '');
    fresh.setAttribute('data-name', box.getAttribute('data-name') || '');
    box.replaceWith(fresh);
    pbInit(fresh);
  },
  true,
);
