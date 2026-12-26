# Changelog

## [0.4.1](https://github.com/Battleroid/loom/compare/v0.4.0...v0.4.1) (2026-12-26)


### Dependencies

* **deps:** bump alpine from 3.24.4 to 3.25.0 in /deploy/backup in the docker-minor-patch group ([#32](https://github.com/Battleroid/loom/issues/32)) ([581969b](https://github.com/Battleroid/loom/commit/581969b8aaaf2967bba7221f2ecb25f17a8fa64e))
* **deps:** bump alpine from 3.25.0 to 3.25.1 in /deploy/backup in the docker-minor-patch group ([#50](https://github.com/Battleroid/loom/issues/50)) ([581913c](https://github.com/Battleroid/loom/commit/581913c1ba0a06c6b12ad8018925304dae1cada4))
* **deps:** bump axllent/mailpit from v1.34.0 to v1.34.1 in /deploy/demo in the compose-minor-patch group ([#33](https://github.com/Battleroid/loom/issues/33)) ([c3565be](https://github.com/Battleroid/loom/commit/c3565be410171962472fff9218bb605da331fbba))
* **deps:** bump axllent/mailpit from v1.34.0 to v1.34.1 in /deploy/e2e in the compose-minor-patch group ([#35](https://github.com/Battleroid/loom/issues/35)) ([b91bffc](https://github.com/Battleroid/loom/commit/b91bffcf1e801aac4a94d9977987f24af40d98a5))
* **deps:** bump axllent/mailpit from v1.34.1 to v1.35.0 in /deploy/demo in the compose-minor-patch group ([#45](https://github.com/Battleroid/loom/issues/45)) ([99569f3](https://github.com/Battleroid/loom/commit/99569f38cc62cdc2d092af04573826671c579be1))
* **deps:** bump axllent/mailpit from v1.34.1 to v1.35.0 in /deploy/e2e in the compose-minor-patch group ([#44](https://github.com/Battleroid/loom/issues/44)) ([7059414](https://github.com/Battleroid/loom/commit/7059414df03a789c8a78ac77c9ca3a01db4d1b59))
* **deps:** bump golang from 1.27.4-alpine3.24 to 1.27.5-alpine3.24 in /docker in the docker-minor-patch group ([#43](https://github.com/Battleroid/loom/issues/43)) ([8881860](https://github.com/Battleroid/loom/commit/88818609a31f93a13bae15f5ce4b32c29b719ce7))
* **deps:** bump node from 24.22.3-alpine3.24 to 24.23.0-alpine3.24 in /sync in the docker-minor-patch group ([#34](https://github.com/Battleroid/loom/issues/34)) ([63c7ede](https://github.com/Battleroid/loom/commit/63c7ede639c3e065727b59079d8d4619db88391d))
* **deps:** bump node from 24.23.0-alpine3.24 to 24.24.0-alpine3.24 in /sync in the docker-minor-patch group ([#42](https://github.com/Battleroid/loom/issues/42)) ([76aeac8](https://github.com/Battleroid/loom/commit/76aeac895395243ab7af88ffa5ca7b661ccca55b))
* **deps:** bump the canvas-minor-patch group across 1 directory with 5 updates ([#48](https://github.com/Battleroid/loom/issues/48)) ([ad34c3f](https://github.com/Battleroid/loom/commit/ad34c3f813b6e1de2c4af78700ebb1efa14b53b7))
* **deps:** bump the docker-minor-patch group across 1 directory with 3 updates ([#51](https://github.com/Battleroid/loom/issues/51)) ([ce18993](https://github.com/Battleroid/loom/commit/ce18993e1fe1e2d9373c2067e1a6ad4c38f2541b))
* **deps:** bump the docker-minor-patch group with 2 updates ([#36](https://github.com/Battleroid/loom/issues/36)) ([96746e1](https://github.com/Battleroid/loom/commit/96746e164bf59367e53388aab4f836358e88725f))
* **deps:** bump the go-minor-patch group across 1 directory with 5 updates ([#40](https://github.com/Battleroid/loom/issues/40)) ([6c35a72](https://github.com/Battleroid/loom/commit/6c35a72d4042a98b349e43d23eca25dfd64afb78))
* **deps:** bump the sync-minor-patch group across 1 directory with 4 updates ([#49](https://github.com/Battleroid/loom/issues/49)) ([df3ea21](https://github.com/Battleroid/loom/commit/df3ea216205d8de2faf82eecdc69488fa633cc18))

## [0.4.0](https://github.com/Battleroid/loom/compare/v0.3.0...v0.4.0) (2026-11-28)


### Features

* **home:** boards as CollectionCards with live board previews ([#29](https://github.com/Battleroid/loom/issues/29)) ([20df2fb](https://github.com/Battleroid/loom/commit/20df2fbd9c16e798e2c0b8a2fd2a6bbe5e4857b1))

## [0.3.0](https://github.com/Battleroid/loom/compare/v0.2.0...v0.3.0) (2026-11-28)


### Features

* **canvas:** notes on media and link cards ([#26](https://github.com/Battleroid/loom/issues/26)) ([672ef77](https://github.com/Battleroid/loom/commit/672ef772b4fb2d48287836627bf50dd8683fabbd))
* **canvas:** point at collaborators who are off screen ([#19](https://github.com/Battleroid/loom/issues/19)) ([fd39bde](https://github.com/Battleroid/loom/commit/fd39bdef751f4688442b3a4ef029e008d7e04299))
* **keys:** API keys survive a password change ([#28](https://github.com/Battleroid/loom/issues/28)) ([6fbaef9](https://github.com/Battleroid/loom/commit/6fbaef94741cddca7847fe202621904461797981))
* **keys:** personal API keys with scopes ([#23](https://github.com/Battleroid/loom/issues/23)) ([756c92c](https://github.com/Battleroid/loom/commit/756c92c4e5b9497c04e1fd5a35c2819fc13b3c9f))
* **library:** personal media library with a board panel ([#25](https://github.com/Battleroid/loom/issues/25)) ([90fe2e6](https://github.com/Battleroid/loom/commit/90fe2e6a9b6a0120f60a7dd77d1aa0fa0e7f4e2e))
* **ui:** kit c5f2b7a, AvatarEditor for profile pictures ([#18](https://github.com/Battleroid/loom/issues/18)) ([b58f067](https://github.com/Battleroid/loom/commit/b58f067d38a8c7f2e572a514307ec304b29e3d7b))
* **userscript:** send X and Instagram posts to your loom library ([#24](https://github.com/Battleroid/loom/issues/24)) ([d47f3b7](https://github.com/Battleroid/loom/commit/d47f3b70e49b6ce2ff0d80a4baf0b3d2bce16e39))


### Bug fixes

* **admin:** compact recent activity on the overview ([#17](https://github.com/Battleroid/loom/issues/17)) ([3845a0e](https://github.com/Battleroid/loom/commit/3845a0e034df007e5916fcfabfb0fcc4ee530aea))
* **userscript:** put the X button on the media corner so nothing shifts ([#27](https://github.com/Battleroid/loom/issues/27)) ([98ec20c](https://github.com/Battleroid/loom/commit/98ec20cc11e30ba67ec027638dea47d759efebb2))


### Documentation

* use the right Patchbay component, and keep the kit current ([#22](https://github.com/Battleroid/loom/issues/22)) ([eb2bf62](https://github.com/Battleroid/loom/commit/eb2bf62df6f3790653f46ec06f7e234d4dc65bb4))

## [0.2.0](https://github.com/Battleroid/loom/compare/v0.1.1...v0.2.0) (2026-11-28)


### Features

* **admin:** admin panel with invites, audit log and SSO status ([#14](https://github.com/Battleroid/loom/issues/14)) ([5e59597](https://github.com/Battleroid/loom/commit/5e595970564f57ef1ef02e79d662eb93836d115c))
* **admin:** audit actions as scope tokens ([#16](https://github.com/Battleroid/loom/issues/16)) ([42d7243](https://github.com/Battleroid/loom/commit/42d7243fb96775ba5c70de4089972549117d57ca))
* **avatars:** profile pictures, shown in presence and member lists ([#7](https://github.com/Battleroid/loom/issues/7)) ([335989d](https://github.com/Battleroid/loom/commit/335989ded9d4af2d2a7ccdda4bfd6b4cafbb8dda))
* **embeds:** multi-photo X and Instagram cards, a quiet live-post tag, and link layout defaults ([#13](https://github.com/Battleroid/loom/issues/13)) ([b8a9299](https://github.com/Battleroid/loom/commit/b8a9299ed506c1f90f086bb71741fa43e3be41c9))
* **mail:** Sender interface for outgoing email ([2a0c58b](https://github.com/Battleroid/loom/commit/2a0c58b47cc1e2e74e169fe717b7261507481625))
* **mail:** SMTP email for board shares ([#10](https://github.com/Battleroid/loom/issues/10)) ([45d1cb9](https://github.com/Battleroid/loom/commit/45d1cb945784006fece7c18bb3fb2dc9cfdbb02a))
* show the running version and commit ([#12](https://github.com/Battleroid/loom/issues/12)) ([1d54c92](https://github.com/Battleroid/loom/commit/1d54c920336adaa57063e352d80cfdf886fda1d8))
* **ui:** user menu, SSO linking, consistent tables and dialogs, project delete ([#11](https://github.com/Battleroid/loom/issues/11)) ([7a2bbf1](https://github.com/Battleroid/loom/commit/7a2bbf13397de1909acdb9ceed93f97547512486))


### Bug fixes

* **canvas:** make rotation discoverable with a distinct knob, a menu group and Ctrl+[ / Ctrl+] ([#8](https://github.com/Battleroid/loom/issues/8)) ([ce0e633](https://github.com/Battleroid/loom/commit/ce0e633934c75b34668853da2c1a81bea51f61db))
* **share:** explain edit links to signed-out visitors instead of a bare sign-in ([#9](https://github.com/Battleroid/loom/issues/9)) ([d4e05c0](https://github.com/Battleroid/loom/commit/d4e05c030594f3adee27bace8a4c23be998e8542))

## [0.1.1](https://github.com/Battleroid/loom/compare/v0.1.0...v0.1.1) (2026-11-28)


### Dependencies

* **deps:** bump modernc.org/sqlite from 1.62.0 to 1.63.0 in the go-minor-patch group across 1 directory ([#1](https://github.com/Battleroid/loom/issues/1)) ([55ee09e](https://github.com/Battleroid/loom/commit/55ee09e2a18964ae0cb47c5106ab207d0bd3659a))

## 0.1.0 (2026-11-28)


### Features

* **accounts:** admin-made accounts change their temporary password at first sign-in; a password change closes the user's sockets ([7ca874c](https://github.com/Battleroid/loom/commit/7ca874c2c4f02426619acd6cacca83f509983dcc))
* **accounts:** TOTP, passkeys and recovery codes as a second factor, ported from snap-share ([29ea293](https://github.com/Battleroid/loom/commit/29ea2933fcf8afe89ebb3f509d90324075a16220))
* **admin:** mark temporary passwords on the users page ([0a9270b](https://github.com/Battleroid/loom/commit/0a9270bb5ec75c483739d68636824fdf6737335e))
* **board:** the chrome badge and Share button follow the live role through #canvas-root[data-role] ([49501e8](https://github.com/Battleroid/loom/commit/49501e8f3405c59629edfccaf7f978accac9b1cd))
* **canvas:** arrows between nodes, snapping guides and board themes ([2a83006](https://github.com/Battleroid/loom/commit/2a830062522ad567d32f7f1b17d9a99c38669af0))
* **canvas:** arrows between nodes, snapping guides, artistic board themes, one font/size button ([7a0e7a2](https://github.com/Battleroid/loom/commit/7a0e7a2506329bc11e027425ac2cdd2da6c0eb75))
* **canvas:** follow centres on the view centre, avatar strip on registerOverlay, live data-role ([e842507](https://github.com/Battleroid/loom/commit/e842507d6d49cc43b1219e68f7fae23d3d3063d8))
* **canvas:** image, video, audio and file nodes with uploads ([e2e441c](https://github.com/Battleroid/loom/commit/e2e441c4a55d4b4750e94297a9aeb42b2a779653))
* **canvas:** keepAspect may be a function of the node ([f13b0f7](https://github.com/Battleroid/loom/commit/f13b0f77940c520e1c5f37819681679ab6ac1fcc))
* **canvas:** live presence — cursors, selections, typing badges, avatar strip and activity toggles ([e89c9f1](https://github.com/Battleroid/loom/commit/e89c9f16e98dc24cd953257c58fe34db7d5992a9))
* **canvas:** live presence with cursors, selections, avatar strip and activity switches ([5b6c7f1](https://github.com/Battleroid/loom/commit/5b6c7f17ffc33babc667160e87414c0a48c5c0ba))
* **canvas:** multi-select, marquee, resize/rotate handles, node and context menus, clipboard, markdown notes, backgrounds ([d2874ec](https://github.com/Battleroid/loom/commit/d2874ec0201e3d88e2fae69e6d07f718726263da))
* **canvas:** one font-and-size button with a kit menu in the node menu's text row ([0dbd60e](https://github.com/Battleroid/loom/commit/0dbd60e21680c5750263570a13aeb58a4e2fbe5a))
* **canvas:** toolbar and overlay seams, lod prop, paste rewrite hook, data-w/data-h ([4ffc202](https://github.com/Battleroid/loom/commit/4ffc2029c4caa8e076a4227b9638b178d9c93504))
* **embeds:** link nodes with post and media layouts, URL paste ingest, e2e spec ([8761ed5](https://github.com/Battleroid/loom/commit/8761ed50f64d27c4fbb2a9beb9a05a22793ffcd4))
* **embeds:** server-side link unfurls through netguard, with re-hosted assets ([8864611](https://github.com/Battleroid/loom/commit/8864611f7c873f2d8499aa7336f69ce474ae92e3))
* export a project as a zip and import it on any loom instance ([3db2b6d](https://github.com/Battleroid/loom/commit/3db2b6d1448a8e25d09024328dae6cd51cc24ec1))
* **export:** Export and Import project on the projects page; e2e cross-user round trip ([abcb877](https://github.com/Battleroid/loom/commit/abcb8773197cf218bffcddb8024913479a1b7b33))
* **export:** project export and import (zip format v1, API and CLI) ([fafbe15](https://github.com/Battleroid/loom/commit/fafbe15903c90893442d0cacaede1091bc5930c4))
* **home:** site admins see all projects; archived projects can be listed and restored by their owner or an admin ([0aa3058](https://github.com/Battleroid/loom/commit/0aa30584184ae248239e5a4f1d98148da4b75155))
* **media:** upload, serve, copy and GC for board media ([6819b36](https://github.com/Battleroid/loom/commit/6819b36745b218209dcd801be43450b808c25874))
* **perms:** members, share links, view cookie, admin users and settings ([128ad1a](https://github.com/Battleroid/loom/commit/128ad1ae9f0bb5647d053bbb1b00145e44eff025))
* **purge:** soft-deleted boards are purged after LOOM_DELETED_BOARD_RETENTION with their media blobs and the link previews only they showed ([e9b1b36](https://github.com/Battleroid/loom/commit/e9b1b36946b9448e6b2b695e33ecb4091636638b))
* **sync:** guests see collaborators anonymised in awareness ([2df3ff9](https://github.com/Battleroid/loom/commit/2df3ff9961c691d2e54eae22123e8b9701ec6190))
* two-factor sign-in with TOTP, recovery codes and passkeys ([3c67108](https://github.com/Battleroid/loom/commit/3c671089de8828b5e9f8d0b281dff0ac143a24a2))


### Bug fixes

* **accounts:** only failed sign-ins count against the per-address limit; resolve the client address before logging ([94ff9be](https://github.com/Battleroid/loom/commit/94ff9be4b0fa8123ab05d74d2ecedf3fd3204430))
* **app:** the internal listener logs the sidecar's address; e2e keeps Caddy's address beside the loom log ([ec798f4](https://github.com/Battleroid/loom/commit/ec798f432b08f951a5634b3b1851d0bd6eea2aa3))
* **boards:** rate-limit socket tickets per principal ([5e268fc](https://github.com/Battleroid/loom/commit/5e268fc7ff2bde25e5d5f855a46d97b5b72b9af9))
* **boards:** the home page drops a board as soon as the edit link behind it expires ([0b0704e](https://github.com/Battleroid/loom/commit/0b0704e9a61ac32503e523943c846083babc45b8))
* **build:** create the toolchain cache dirs before containers mount them ([049c30c](https://github.com/Battleroid/loom/commit/049c30c40f6c686b6c4f5f697819b87678bf612d))
* **canvas:** connectors clear of the resize pills and under them; a cheaper Darkroom note shadow ([aad6d6e](https://github.com/Battleroid/loom/commit/aad6d6e4c03a858a54f7f562e7c88edd7b014c03))
* **canvas:** font/size change and its re-fit are one undo step; fit the rendered view; link clicks never start editing; minimap colours ([7e9de77](https://github.com/Battleroid/loom/commit/7e9de77be5f5ba3fc3391d0bedb85532d5b12bc0))
* **canvas:** key guests by their own id, keep the share switch across reloads in e2e ([a245317](https://github.com/Battleroid/loom/commit/a2453171fd42f71087b679cd22dcb8ecc63ac5f8))
* **canvas:** twitter.com/x.com and youtu.be/youtube.com count as one site on link cards ([1557676](https://github.com/Battleroid/loom/commit/1557676c0a37895c34835a662dcc66e98b7f3891))
* **config:** LOOM_MAX_IMPORT is read with the other sizes and a bad value fails at startup ([39782da](https://github.com/Battleroid/loom/commit/39782dad842a583d3e59e968715dcbe1c14589b2))
* **deploy:** the e2e stack trusts every private range and the demo pins its edge subnet, so logs carry the real client address ([3d9bc39](https://github.com/Battleroid/loom/commit/3d9bc39fbf6a1deb12d70c2e55560e6c186f97e1))
* **docschema:** sanitise the projection and refs so one bad value cannot block every snapshot ([7e87f0c](https://github.com/Battleroid/loom/commit/7e87f0c6ec1a2d7c50c3c2ef2f78be65b02db5b2))
* **embeds:** room for the live button on text-only posts; corner play on title cards ([2a5fc6f](https://github.com/Battleroid/loom/commit/2a5fc6f26482a9978f567193de1fdae75a32bb7e))
* **export:** boards export in creation order; same-millisecond updates count as unflushed ([696da2f](https://github.com/Battleroid/loom/commit/696da2f7f766256d831df6d6f885a7cee986b2a0))
* **exportimport:** export a board member's role without edit-link grants ([22b3ffb](https://github.com/Battleroid/loom/commit/22b3ffb3d5d9b8bdc57dd9c34a784c0082e8e5bb))
* **export:** imports accept every export this server writes; addMembers only on an email match; cap docs held in memory ([0e2bcc3](https://github.com/Battleroid/loom/commit/0e2bcc3b713852bc9b3b1e1bd7ce9305191ff9d9))
* **perms:** dialog Enter and Cancel, rate-limit only misses, honest role toast; e2e for home, users and settings ([a93014d](https://github.com/Battleroid/loom/commit/a93014db7a8bb70e332b3800f10c2ffddc0ed2f8))
* **share:** edit links join only by POST from a confirm page; expired edit links act like a revoke; 20 s tickets with repeated kicks; guests made members reconnect ([f46d276](https://github.com/Battleroid/loom/commit/f46d276892892acd5d1eac76db257eaf8afc41e8))
* **share:** sweep rows of revoked edit links; exempt site admins from the member lookup limit ([e683ea8](https://github.com/Battleroid/loom/commit/e683ea85f65b5cbccc82a9e4e34d4db921b2d0b1))
* **sync:** bound what one socket can make the sidecar buffer or compute, and unload gone or failing boards ([79c80fb](https://github.com/Battleroid/loom/commit/79c80fb1f8e25c0fd9f589d2a098477788ad0ea1))
* **sync:** relay presence as droppable, so a presence flood cannot get backed-up sockets cut off ([f63c108](https://github.com/Battleroid/loom/commit/f63c10899520d17f8d481e63e45b24cfb1622a7b))
* **unfurl:** a purge collecting a preview mid-request no longer fails POST /api/unfurl ([33ed7b3](https://github.com/Battleroid/loom/commit/33ed7b32ea8e634c6bb0deaf82ae02f4e14ef464))
* **unfurl:** unfurl-check uses the 5 MiB image cap; docs: import preview caps ([a1d4c4a](https://github.com/Battleroid/loom/commit/a1d4c4adcee1dfb86eda6434b0c6b627ec0fec4a))
* **unfurl:** view-link guests get previews through ResolveRequest; one web.SetRawHeaders for media and unfurls ([aa0b4d7](https://github.com/Battleroid/loom/commit/aa0b4d721df059642633080841c22905918f63bb))


### Performance

* **canvas:** Darkroom cards at low zoom take the small card shadow, so a pan no longer composites ~490 layers ([527d261](https://github.com/Battleroid/loom/commit/527d26119d0e3070dc62557119deb39969dad911))
* **canvas:** edges on one world-space canvas in its own layer; menus close on Escape themselves and never on a late mount effect ([2d4d9dd](https://github.com/Battleroid/loom/commit/2d4d9ddae4f22c9a2b851e63a160f6e7f7ca9b3e))
* **canvas:** pan without restyling every node; world layer promoted only while the view moves ([f6a439e](https://github.com/Battleroid/loom/commit/f6a439eec705fceb4eb056bda78e2c6ea078ecf9))


### Security

* **auth:** per-address login budgets, reset-password CLI, session rotation, SSO kicks and setup guard ([6c6ddef](https://github.com/Battleroid/loom/commit/6c6ddef55e3f29ce04e4abb8d39ecfe1cd87e8e1))
* **export:** import refuses __proto__/constructor/prototype node and edge ids ([cfea277](https://github.com/Battleroid/loom/commit/cfea277f9993731e7c890a4a3a49f17c63d1ef17))
* **exportimport:** private imported previews, no email leaks, doc budgets ([cdf3f3f](https://github.com/Battleroid/loom/commit/cdf3f3f97654ba59aceefdb038002515367314d0))
* import caps preview assets per preview and per board; narrower thumb stand-in; JPEG pass budget from real files ([6f7a973](https://github.com/Battleroid/loom/commit/6f7a973ab11039e4eeabf62d5a900c2271730503))
* JPEG scan-bomb guard, large-image thumbs, link card canonical URL, preview quotas and GC, import cannot poison previews, export email rules ([ea7c330](https://github.com/Battleroid/loom/commit/ea7c330f44436a8f4f4b4bc24a3eb401833df43f))
* lockout-proof sign-in limits, reset-password CLI, kicks on SSO changes and logout, session rotation ([64c54ac](https://github.com/Battleroid/loom/commit/64c54ac9183112ea380004f6d1b38a613265d725))
* **media:** bound thumbnail decode work; no original behind a missing thumb ([5a0fcce](https://github.com/Battleroid/loom/commit/5a0fccef4d98f2e71accb1ed43493ba07c007d98))
* redact secrets from Caddy logs; harden backup against symlink races and open permissions ([7872037](https://github.com/Battleroid/loom/commit/7872037996a69cbc87442d93752c9d43b6c923bc))
* redact tokens from Caddy logs; harden backups against symlink races ([8a1b8f6](https://github.com/Battleroid/loom/commit/8a1b8f67527f3941fdf3142e6482a752f8a3f8f3))
* sidecar flood limits, sanitised projections, board-gone unload and memory budget ([ec8d0a8](https://github.com/Battleroid/loom/commit/ec8d0a8c95e1328d13f04ec758c26503123028a3))
* **unfurl:** assets count toward the board quota, smaller caps, GC; card links to the canonical URL ([7ab6149](https://github.com/Battleroid/loom/commit/7ab6149128682de660d7f4fca30443aa4052e46c))


### Documentation

* abuse limits, memory budget and guest-visible author ids; pin the sync base image and cap its memory ([e621e69](https://github.com/Battleroid/loom/commit/e621e69d347303fe878295bce63fb5546a237625))
* **auth:** sign-in limits, reset-password, SSO group timing and link-by-email; e2e lockout and recovery spec ([49e3f49](https://github.com/Battleroid/loom/commit/49e3f495c6d900fe32fba4fab4f6543b307f70d7))
* **contracts:** canvas test hooks, style.sized, meta.bg presets and the clipboard format ([b36efed](https://github.com/Battleroid/loom/commit/b36efed424443f6735300255ae0027c54b6412f1))
* **contracts:** permissions, share links, members and admin APIs; e2e perms spec ([6896aef](https://github.com/Battleroid/loom/commit/6896aef3bb37a1cda594446da2b928079369ff6d))
* **contracts:** the home list applies edit-link expiry before the sweep too ([ed71846](https://github.com/Battleroid/loom/commit/ed7184639823393ef226e4afd86ac9d6234dffb6))
* CSP spike findings and canvas notes in contracts ([a0f084a](https://github.com/Battleroid/loom/commit/a0f084a37ba1dd77da7e676ba48c44664fe360f8))
* deploy, backup, sharing and export guides, README banner, ghcr image refs ([0744fe1](https://github.com/Battleroid/loom/commit/0744fe1998e2369ef5dab46ae02a0cd1e380088f))
* drop the README screenshot placeholders; the banner shows the app ([6c5a2ff](https://github.com/Battleroid/loom/commit/6c5a2ff44b2a17cc377fba01d06e737ff4473e31))
* export format v1; contracts for export and import, LOOM_MAX_IMPORT; CLI test ([418a92f](https://github.com/Battleroid/loom/commit/418a92f0d00d28d406ffb4a5743a71656a1ddda2))
* Gitea SSO setup ([815e563](https://github.com/Battleroid/loom/commit/815e563b0e7ef4567d328ca32993317601283682))
* README with banner, deploy, Gitea SSO, sharing, export/import and backup guides ([3ac4d50](https://github.com/Battleroid/loom/commit/3ac4d50493c25433fb5b6e8dc73e45ae23de1727))
* two-factor authentication (security.md), LOOM_REQUIRE_MFA, reset-mfa and the MFA contracts; e2e: mfa spec ([43e07b2](https://github.com/Battleroid/loom/commit/43e07b24bef36a7b7932c20f28bb28d7e433d753))
