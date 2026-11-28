# Send posts from X and Instagram

loom has a userscript that puts a small **→ loom** button on posts on X and Instagram. Click it and the post goes into your [loom library](library.md), with its media and text copied into loom, so it is still there if the post is deleted. This page is for the people using it; the exact interface is in [contracts](contracts.md).

## Install

1. Install a userscript manager in your browser: [Violentmonkey](https://violentmonkey.github.io/) or [Tampermonkey](https://www.tampermonkey.net/). Both work.
2. In loom, open **Settings › API keys** and create a key. Give it a name such as "browser", and the **library:write** scope. Add **library:read** too if you want **Test connection** to work. Copy the key: loom shows it once.
3. On the same page, click **Install userscript**. Your manager opens the script and offers to install it. Accept. The script already knows your loom's address; it is served from `https://loom.example.com/userscript/loom.user.js` on your own instance.
4. Open x.com or instagram.com, open your manager's menu, and choose **Set loom API key**. Paste the key. If you skip this, the first click on **→ loom** asks for it.
5. Optional: choose **Test connection** from the same menu. It should say "Your key works".

Updates come from your loom: the manager checks the same address, and the script's version follows loom's, so upgrading loom offers the matching script.

## Use

Hover a post and **→ loom** appears. It never moves anything on the page:

- **X:** over the top-right corner of the post's photo, photo grid or video, clear of X's ALT and GIF badges and video controls. On a post with no media it sits in the header, left of the ⋯ menu. Clicking anywhere else on a photo still opens it.
- **Instagram:** in the post's action row, after share. On profile and explore grids it sits in a tile's top-left corner.

It works on:

- **X:** the timeline, lists, search, a post's own page and its replies. On a quote post it saves the quoting post (the one you're hovering), and you can open the quoted one to save that.
- **Instagram:** feed posts and reels, the post window you get from a profile, a post's own page, and profile grid tiles.

The button shows **saving…**, then **saved ✓**, or **in library ✓** when the post was already in your library (you never get duplicates). If something goes wrong it says why, and hovering it gives the details:

| Label | Means |
|---|---|
| **bad key** | loom refused the key: it was revoked, expired or mistyped. Set a new one with **Set loom API key**. |
| **no access** | The key works but lacks **library:write**. Make a key with that scope. |
| **library full** | Your library has reached its storage limit (`LOOM_MAX_LIBRARY_BYTES`). Delete things you no longer use from **Library**. |
| **can’t save** | loom can't make a preview of that link. |
| **slow down** | Too many saves in a minute. Wait a moment. |
| **offline** / **timed out** | Your browser couldn't reach loom: you're offline, loom is down, or (away from home) it isn't reachable from where you are. |

**Open my loom library** in the manager's menu opens your library in a new tab.

## What it sends

Nothing at all until you click **→ loom**. Then one request goes to your loom, and only your loom:

```http
POST /api/library/items
Authorization: Bearer loom_…
Content-Type: application/json

{"url": "https://x.com/NASA/status/2041707173428748594"}
```

That is the post's public permalink (`https://x.com/{user}/status/{id}`, `https://www.instagram.com/p/{code}/` or `…/reel/{code}/`), read from the post's own link. The script never sends cookies (from X, Instagram or loom), the page, what you were looking at, or anything else. loom then fetches the post itself, the same way it does when you paste a link onto a board. Instagram and X never see a request from the script.

The key is stored by your userscript manager, not by the site. It can only add to and list your library: it can't open boards, act as you anywhere else, or reach the admin pages. Revoke it in **Settings › API keys** at any time.

## Troubleshooting

- **No button appears.** Check the script is enabled in your manager and that you're on `x.com`, `twitter.com` or `www.instagram.com`. The button only shows while the pointer is over a post (on touch screens it is always shown). Promoted posts and ads have no permalink and get no button.
- **"bad key" right after setting it.** The key was copied with something missing. Create a new one and paste it again; loom keys start with `loom_`.
- **"offline" while loom works in another tab.** Your manager may be blocking the request: Tampermonkey asks the first time a script talks to a new site. Allow your loom's address. The script declares it with `@connect`, so Violentmonkey allows it already.
- **It saved the wrong post, or the button is in an odd place.** X and Instagram change their pages often, and the script reads each post's own link from the page. Open an issue on the loom repository with the address of the page you were on.
- **You moved loom to a new address.** Install the script again from the new address. It has the old one built in.
