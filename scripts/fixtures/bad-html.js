// Fixture for scripts/check-no-html.mjs: every line below must be caught. Never imported.
el.innerHTML = name;
el.insertAdjacentHTML("beforeend", name);
new DOMParser().parseFromString(name, "text/html");
document.createRange().createContextualFragment(name);
document.write(name);
frame.srcdoc = name;
