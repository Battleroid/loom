# UI patterns

The pages Go renders (`internal/web/templates`) are built from the vendored Patchbay kit (`internal/web/static/vendor/patchbay`). This page lists the few patterns every page follows, so new work and the admin pages look the same. `home/home.html`, `settings/settings.html` and `_layout/base.html` are the reference. To pick a component, read the kit's component guide, `docs/dev/patchbay/COMPONENT-GUIDE.md`, and that component's `docs/dev/patchbay/components/<Name>/README.md`.

## Page head

Every app page opens with the kit's page head. The primary action comes last.

```html
<header class="pb-pagehead">
  <h1 class="pb-pagehead__title">Projects</h1>
  <p class="pb-pagehead__desc">One sentence on what the page is for.</p>
  <div class="pb-pagehead__actions">…secondary buttons… <button class="pb-btn pb-btn--primary">New project</button></div>
</header>
```

- Sections inside the page use `h2`; dialogs use `h3.pb-dialog__title`.
- Buttons: `pb-btn--primary` for the page's one main action; plain `pb-btn` for other actions in the head; `pb-btn--sm` inside sections and rows; `pb-btn--ghost pb-btn--icon pb-btn--sm` for icon-only buttons, always with an `aria-label`.
- The old `.loom-pagehead` is kept only until the last page moves off it.

## Tables

Every list of things with more than a name is a kit DataTable:

```html
<div class="pb-tablewrap loom-table">
  <div class="pb-tablescroll" data-stack>
    <table class="pb-table pb-table--compact" aria-labelledby="section-heading-id">
      <thead><tr>
        <th scope="col">Board</th>
        <th scope="col">Access</th>
        <th scope="col" class="pb-num">Updated</th>
        <th scope="col" class="pb-cell-actions"><span class="pb-sr">Actions</span></th>
      </tr></thead>
      <tbody><tr>
        <td class="pb-table__name"><a href="/b/…">Moodboard</a></td>
        <td><span class="pb-badge" data-status="ok"><span class="pb-icon"></span>can edit</span></td>
        <td class="pb-num pb-mono"><time datetime="2026-11-28T10:00:00Z">2026-11-28</time></td>
        <td class="pb-cell-actions">…row menu…</td>
      </tr></tbody>
    </table>
  </div>
</div>
```

- **Wrapper:** `.pb-tablewrap` > optional `.pb-toolbar` > `.pb-tablescroll[data-stack]` > `table.pb-table.pb-table--compact`, with an optional `.pb-table__foot`. Every table is compact, so every row has the same height. `data-stack` turns rows into cards on narrow screens. Label the table with `aria-labelledby` (its section heading) or `aria-label`.
- **One kind of thing per column.** Never put a name, a badge and a date in one cell. The first column is the row's name: `td.pb-table__name`, a link when the row opens something. Meta such as a role, an owner or a count goes in a column of its own.
- **Alignment:** text and people on the left. Counts go in `td.pb-num` with `th.pb-num`, right-aligned. Dates go in `td.pb-num.pb-mono` holding a `<time datetime>`, also right-aligned. A status is a single `.pb-badge[data-status]`.
- **Empty values:** an empty cell shows `—`. An empty table is one row whose single `td.pb-table__empty` spans every column.
- **Row actions:** the last column is `th.pb-cell-actions` (header text `span.pb-sr` "Actions"). Each row's `td.pb-cell-actions` holds exactly one ghost icon button that opens a kit Menu:

  ```html
  <button type="button" class="pb-btn pb-btn--ghost pb-btn--icon pb-btn--sm" popovertarget="bm-ID" aria-haspopup="menu" aria-label="More for Moodboard"><span class="pb-icon pb-icon--more"></span></button>
  <div class="pb-menu" role="menu" id="bm-ID" popover data-align="end">
    <button type="button" class="pb-menu__item" role="menuitem">Rename</button>
    <hr class="pb-menu__sep">
    <button type="button" class="pb-menu__item pb-menu__item--danger" role="menuitem">Delete…</button>
  </div>
  ```

  Name each row's button after its row ("More for …"). Destructive items come last, after a separator, and open a `pbConfirm`. Data with a name you can retype uses `typeToConfirm`. Don't put text buttons in cells. A row that can't be changed shows `—` in the actions cell. `js/app.js` closes the menu when one of its items is used.
- **Sorting** only where it helps: `aria-sort` and `button.pb-th-sort` on that header.

### Activity feeds

A short "what happened" list on a dashboard (the admin overview's Recent activity) is a compact table that sizes itself to its content: who, action (a `pb-scope` token), target, then the time as the last column, muted and right-aligned like any date. Only the target is flexible; it takes the leftover width and is cut with an ellipsis (`max-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap`, with the full text in `title`), so one long value can't stretch a column. Every other cell is `white-space: nowrap; width: 1%`. Keep the markup in step with the audit log's rows (`scopeToken()` in `js/admin.js`).

## Boards as cards

A project's boards on the projects page are kit CollectionCards in a `ul.pb-collgrid`, not a table: they are things you open, and the cover shows what is on each (`docs/contracts.md`, "Board previews"). Each `li.pb-coll` has the cover, the role badge in `.pb-coll__badges` when the user isn't an owner, `h3.pb-coll__title > a.pb-coll__link` (the link covers the card), and a `.pb-coll__foot` with the meta (count first, then the date) and the owner's `button.pb-coll__menu`, which opens the same row-actions Menu as a table row and sits outside the link. Project editors get a last `li.pb-coll--new` tile that opens the New board dialog. Because the cards are the surfaces, the project around them is a plain headed section with a rule between projects, not a card. The archived and admin listings stay tables.

## Lists of settings

A short set of rows that each describe one thing with a state and one action (the ways to sign in, the second factors) is a kit list, not a table: `ul.pb-list > li > div.pb-item`. Each row has a `pb-item__lead` icon, then `pb-item__title` and `pb-item__desc` holding a `pb-status` word and a `loom-meta` hint, then `pb-item__end` with at most one or two `pb-btn--sm` buttons.

## Dialogs

- **Create and edit dialogs** open from a button with `data-pb-open="#dialog-id"`: `dialog.pb-dialog.pb-dialog--sm` > `form` > head, `pb-dialog__body pb-form`, and a foot with Cancel, then the action.
- **Enter:** give the form a single submit button, the action. Make Close and Cancel `type="button" data-dialog-close` (`js/app.js` closes the dialog), so Enter in a field always runs the action. The form posts with `data-api` (`js/app.js`, errors as toasts). A form with `method=dialog` and several value buttons uses `enterClicks` (`js/lib.js`) instead.
- **Confirms** use `pbConfirm` with a question as the title, what is lost, and the verb on the button ("Delete project").

## Toggles

A setting that takes effect at once, such as a list filter, is a kit Switch: `label.pb-choice > span (the name) + input.pb-switch[type=checkbox][role=switch]`. Name it after what it shows ("Show archived"), not after the action. A filter switch may reload the page with a query parameter (`?archived=1`).

## Header

`_layout/base.html` draws the top bar: the wordmark, then the user menu (`user.menu`). The menu's button shows the avatar (`{{template "user.avatar" (dict "Name" … "Avatar" … "Size" 24)}}`, `_partials/avatar.html`) and the username. The menu holds Settings, Admin (site admins), the theme switch and Sign out, which is a POST form, with a muted `loom {version} · {commit}` line at its foot. Pages add nothing to the bar. The Settings photo field names the menu avatar in `data-avatar-sync="[data-user-menu] [data-avatar]"`, so a new photo shows there at once.
