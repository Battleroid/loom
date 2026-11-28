# Vendored browser files

| Path | Package | Version | Source | Integrity |
|---|---|---|---|---|
| `patchbay/` | Patchbay design kit: `patchbay.css`, `patchbay.mjs` (ES module; `pbInit` and the kit behaviours, imported by `js/app.js`), `pb-theme-boot.js` (blocking theme boot in `<head>`), `tokens.json`, `fonts/` (SIL OFL 1.1, `fonts/OFL.txt`), `LICENSE` (MIT). Icons are data URIs inside the CSS. Its docs for UI work are in `docs/dev/patchbay`. | `main`, commit `ba5b2605bcafd72aed8b12e47494a874af457ac4` | https://github.com/Battleroid/patchbay-ui-kit | per file below, checked by `TestVendoredPatchbayHashes` and `TestVendoredPatchbayDocs` |

## Patchbay files

Copied byte for byte from the commit above (`git archive ba5b260 patchbay.css patchbay.mjs pb-theme-boot.js tokens.json LICENSE fonts`). Update a file and its line here together, or rerun `scripts/vendor-patchbay.sh`.

| File | sha256 |
|---|---|
| `patchbay/patchbay.css` | `b2f62cafab0409799b073a08209b649cd8c91361fbe4f87ae242e94b82e5794c` |
| `patchbay/patchbay.mjs` | `055b50af598f70aef234c0462a23acaee2117542f0bc30825ffed9bd63446aa4` |
| `patchbay/pb-theme-boot.js` | `83521b2a6af88ff92fcefc07296804f24ba34a9ee767708e88697b30de8b5f9e` |
| `patchbay/tokens.json` | `0044aded7aafe813e4557deb8c2ae61dc0bcc20f4a2c75a97333e4ff5a599747` |
| `patchbay/LICENSE` | `82cf35057df8e0d5cf86be124cd2db163ca4613a5b1a4c6cbf603e2d5b6add3b` |
| `patchbay/fonts/OFL.txt` | `55d463b463e4673f2255163d4d123055285dc0209af3564185f18dcbe0316e5e` |
| `patchbay/fonts/ObelMono-Italic-VF.woff2` | `a59638d917e31e3a7a1a5ea07937142911a7bdb8900fd86a78ab956a16212476` |
| `patchbay/fonts/ObelMono-VF.woff2` | `d1fd3dfb55420d2d39414ea4a9757e427718910009131527eedf911ae702fb0f` |
| `patchbay/fonts/SourceSerif4-Italic-Variable.woff2` | `96e6393209728ab93c334ae739af8a040cd2006c82e8614d6465a8084db88f89` |
| `patchbay/fonts/SourceSerif4-Variable.woff2` | `f2ea9c12d2fe9bd3a9589b02ad2c0909da88f30938c91adc838c4f4098f9f9e0` |

## Patchbay docs

`COMPONENT-GUIDE.md` and every `components/<Name>/README.md` from the same commit, in `docs/dev/patchbay` (paths below are from the repo root). Personal names are replaced, so the hashes are of the files as vendored, not the kit's bytes. Rerun `scripts/vendor-patchbay.sh` rather than editing them.

| File | sha256 |
|---|---|
| `docs/dev/patchbay/COMPONENT-GUIDE.md` | `33f3bf5af30acd11380e4e0395f980012065c493b8109c25a1ca75e0c274f1f4` |
| `docs/dev/patchbay/components/AlertEmail/README.md` | `62e9f175c68daa08c62c9a5f3b5fee344bc18e58d321d5da62eae3db9997f7c5` |
| `docs/dev/patchbay/components/ApiTokens/README.md` | `695bc16608c7413a7fd2c2f93d65e38517a9cfbbae4e46a885be9f6dc267bb1a` |
| `docs/dev/patchbay/components/AppIcons/README.md` | `bfaf2992b9b5ec5578a6cf8d0026d182e957d591cdd25fb4b6623070423c1267` |
| `docs/dev/patchbay/components/AppShell/README.md` | `7a9d92bff33d1610900babbc2cca2e95014ae9e08a103e5fbb40b0d1e1878d5f` |
| `docs/dev/patchbay/components/AutoSubmit/README.md` | `d5863429ae6dc16d0a6193bb337055910ce3df3ff1d69499001530b8e4fd1ad2` |
| `docs/dev/patchbay/components/Avatar/README.md` | `9080c390ae10d7489464e393af58e0c81e6b2ebd31486653a4477332e87ca011` |
| `docs/dev/patchbay/components/AvatarEditor/README.md` | `888c1633ca1e76abbb127869e90b1ba58ffe76c69f2a5585604e53552e700e62` |
| `docs/dev/patchbay/components/Badge/README.md` | `0ff376d3d6ff02bcc650ccca7a83b32ba0bfe79e93bf2a0efe53dc4e394fffab` |
| `docs/dev/patchbay/components/BarChart/README.md` | `494b67b7ba43d187d48ecea597efa795dc94f03499d2f39ed6b7cba0d400e064` |
| `docs/dev/patchbay/components/Breadcrumbs/README.md` | `336d3f01ff14255a728e17da519b3990f614b86f146030c80fd5112f6bed3d5b` |
| `docs/dev/patchbay/components/BulkActions/README.md` | `98eae47c8de544a8bb2c7fc8be3327af87c8b668b16022cfc1ca7168dcbedc9d` |
| `docs/dev/patchbay/components/BusyRegion/README.md` | `37baa44901eda95448742af51cd4358ee51ff8b39d4333a0c7d36593ec47be1c` |
| `docs/dev/patchbay/components/Button/README.md` | `927d2d15b76fdcfaa0c33f557c06db5ce3459580a41c860a5aa9684682f8192c` |
| `docs/dev/patchbay/components/ButtonGroup/README.md` | `48a74c50c6cd7a69f2e1f8e74ee7d22f7c70c8ea3d7d96d803c7d2528b9e6f6f` |
| `docs/dev/patchbay/components/Card/README.md` | `5c0aec1b6f36a14260eb2df2d44311dff2f28e7cd33525b3c1c32dc2ca7b564d` |
| `docs/dev/patchbay/components/Chart/README.md` | `120e15682de165d7c8461876ffd60713670d74b9aac12edf16c39fe9373a08d7` |
| `docs/dev/patchbay/components/ChartGround/README.md` | `391d4fa3d0ddae5488a4aa41b5522decbee5c99d78d0ac94bce2e157710c3f0d` |
| `docs/dev/patchbay/components/Checkbox/README.md` | `01b8ef510fc088f744fd63971191105b60b65fc86f228bc3fac19bf907d22ee9` |
| `docs/dev/patchbay/components/ChoiceCard/README.md` | `a1d954c1a3c18fcd76c548f4145ca58692e116c17ce31d5467e001d5ec9ffb4b` |
| `docs/dev/patchbay/components/CodeArea/README.md` | `de130e19b35b846a5fa2f1ae592f695e629070622944a49c12bb83051c38043c` |
| `docs/dev/patchbay/components/CodeInput/README.md` | `87b1c7872c52cfc034b14027805b39d5037695df292507c0fd3200a01de2ca51` |
| `docs/dev/patchbay/components/CollectionCard/README.md` | `bcda2a1ec3b3498f1ad29c3becac973886d19825fca08c338f334dbdab47a260` |
| `docs/dev/patchbay/components/ColorPicker/README.md` | `a7b2281262447459da3f36dda4ec65ddb116dd37fbe6026897d98a4b8e76b1db` |
| `docs/dev/patchbay/components/Combobox/README.md` | `70c08d106981e5f7340c13909fefa096666455604c3f8f43fc8da4769ad4becc` |
| `docs/dev/patchbay/components/CommandPalette/README.md` | `15070f6159af1635ac1e29579660125de6f4ab102aab7e716d020cfdfff20d52` |
| `docs/dev/patchbay/components/CommentThread/README.md` | `9b23db56eff7f4a2a6aaeea00bdaa6daf89b7c8799070d166d04b6ed0e2af27a` |
| `docs/dev/patchbay/components/ConfirmAction/README.md` | `cac04c1424949ca9bfd5de63ce589e8533b5d8fb30d3c0088ed8955c6ecd1a45` |
| `docs/dev/patchbay/components/ContextMenu/README.md` | `7b30a7179e68c08cd2f10997cfffcf104ad5d2bf4bc253f7000d0157ef14dac8` |
| `docs/dev/patchbay/components/CopyField/README.md` | `9c503280ee13bd533c57a4c7c15cb9e9a25e2a807ed441f80039468a8a580c54` |
| `docs/dev/patchbay/components/CronBuilder/README.md` | `92f60bd51e78f1b75068533f59de8f671f0a43fca7a9b46f1b9bf8e22f0ce32b` |
| `docs/dev/patchbay/components/Dashboard/README.md` | `41a3ad2ebde558c32bb60fbc3bd97afd186007a151cdd31ae5facff25ba09623` |
| `docs/dev/patchbay/components/DataTable/README.md` | `da942c0fefd0578b553d07463b280b8304b236932651ec7163464728b5bb8c8d` |
| `docs/dev/patchbay/components/DatePicker/README.md` | `dbe92ed4d095d3553ed0cb766b4965548187ba5d123662d24e734006592392bc` |
| `docs/dev/patchbay/components/Density/README.md` | `2762139fb4387b07d950e7a3928e508401e42693c717fc09d5625bad93ea4790` |
| `docs/dev/patchbay/components/DetailList/README.md` | `eed47c358c263c93a1cf9ff3f4ad2f2902135cc801c2e970f07e6d68eca02c52` |
| `docs/dev/patchbay/components/Diagram/README.md` | `58549804f4507363b38d395482b754b70a795718ba2f445aa4b59149881b68da` |
| `docs/dev/patchbay/components/Dialog/README.md` | `479672fcf81fbd4fa749c5674fc0263d4017d1fbe82119b9de9d54717c9b4cce` |
| `docs/dev/patchbay/components/DiffViewer/README.md` | `3dab34e569491736ec4bdfa5ddfa77896347bfa7db1ce3bda416c7e4a2eafaf8` |
| `docs/dev/patchbay/components/Disclosure/README.md` | `c1acac358bb72f62324c8df657e97001a44aee012ec4dc8b0d48b0ab44ae7a0b` |
| `docs/dev/patchbay/components/DropZone/README.md` | `f8e94e86ab50c83795903edec60fd4cc01aae3ea859ea54c964299c731e532d5` |
| `docs/dev/patchbay/components/DualRange/README.md` | `f16bf56d6905a5f21d88f2ac2b8f99e51851c7fe90a0e5fc52664a5443319d43` |
| `docs/dev/patchbay/components/EmptyState/README.md` | `25036f667cd379dae34c79772455886aced29f6fbe7baf89cb95d1ee57de221d` |
| `docs/dev/patchbay/components/ErrorSummary/README.md` | `fdf743df84f64a5f6fe5c8782c2e1be389ec03dcec0e7dbe94db11b49549c221` |
| `docs/dev/patchbay/components/EventCalendar/README.md` | `56f094f4682f2d660a49836a6035b5d6240e70cfe1e5c3ebd46cdb1b6c500ad0` |
| `docs/dev/patchbay/components/Fieldset/README.md` | `a7abfc27d254847f32b6ee89dea43cb10e227622193f99af8bf9324f90114228` |
| `docs/dev/patchbay/components/FileBrowser/README.md` | `8f333f1697aa24f4b7d3ae57c3c0c0e92f5592f73170972704396e7a486ffdd8` |
| `docs/dev/patchbay/components/FilePreview/README.md` | `917e31c958798bacb23387144d5fc672a564987802b1c66e4a4018bf2a8a139d` |
| `docs/dev/patchbay/components/Flow/README.md` | `29b933b9f14021bc42651b55eb8af1a01ec85091811a9756cae243f84f34690b` |
| `docs/dev/patchbay/components/Gauge/README.md` | `0991577cbe51927dede57773484ef4b652d04da7f35ef9a22c70ddfa3bd118a2` |
| `docs/dev/patchbay/components/Heatmap/README.md` | `2baad63efefabbec86d524c7ed04697021dcd4eb5e33d7513749f283f7bea608` |
| `docs/dev/patchbay/components/Histogram/README.md` | `5efd674010fe4199b776b0b2e5e70314c1a2acf96cbecb6e0be8583c0a393972` |
| `docs/dev/patchbay/components/Icons/README.md` | `b3facab5bdc756e533c900a3abdd9adcaec537df79f7163ffe71d6923404c6d6` |
| `docs/dev/patchbay/components/ImageViewer/README.md` | `b0eb31b8d1779af01dd3cc76cea714c80f04513a581864ce34247898def589e9` |
| `docs/dev/patchbay/components/InputTypes/README.md` | `f36d5f41801b8a76637327f5c3c42ae8f735a4917ddcb434ff46a3d38f7e7e83` |
| `docs/dev/patchbay/components/JsonViewer/README.md` | `d99e9851732cbf923b86138abc56f97ce982974d43716039e9e0890b2f4bc78a` |
| `docs/dev/patchbay/components/KeyValue/README.md` | `b828b056a2cc61884c38c6d1cfe74ce2f04c41e5611ff300b24e3c43b657c29b` |
| `docs/dev/patchbay/components/Link/README.md` | `05fd249f3db83f27c7b60967136250d6a2a3bc4b3c3ee95bf2b46f7dd38339f3` |
| `docs/dev/patchbay/components/ListItem/README.md` | `0c7168a74762ed2a3d83e8064d9b49136b0efb4e2d4f9e3163e661ae82787c3c` |
| `docs/dev/patchbay/components/Loading/README.md` | `c0b0bb5ff706a114cf7411eb83e088fa68f962cfe93b30785e73e203b064caa2` |
| `docs/dev/patchbay/components/LogExplorer/README.md` | `20f5f26da9db7a9a2e3718a9bcab890915aa8c5d9d4867a97cc8d540be98d1e4` |
| `docs/dev/patchbay/components/LogViewer/README.md` | `973b0c935067cf4acad4084ba3936f620a1115c689c68b8bd19cbdb8d8a29ee0` |
| `docs/dev/patchbay/components/MarkdownEditor/README.md` | `ca3c6c6ce18896335c4c159b79406194d89ed3c821515b9965d7db670e84e2f7` |
| `docs/dev/patchbay/components/Media/README.md` | `97c9d1a636d2da420ec74a7b4d6ab159885596a06f426df87a78c72f65eeff7a` |
| `docs/dev/patchbay/components/MediaList/README.md` | `4a839b8208dfabb6fe0f2489ae5082814437df8d664cbabaf2e9167f472135a1` |
| `docs/dev/patchbay/components/MediaPlayer/README.md` | `5af2090d551f9fabba9ffe4d8a8013d91a5f2f94827cf3fce3ac48341fc39710` |
| `docs/dev/patchbay/components/MediaState/README.md` | `94d68d66d021ed03c9d4bcbd490bc262466202c72827843199a77a27611f9468` |
| `docs/dev/patchbay/components/Menu/README.md` | `a317ad1d7ddb408e601a24957e8f57a1b5c26f33f31b4c1433a2087a9c9de19a` |
| `docs/dev/patchbay/components/MobileNav/README.md` | `0a59b8ff12b11b7b0f2bc38e5e943f5e50484b0afbddc8e70cd8246af51b190b` |
| `docs/dev/patchbay/components/Notice/README.md` | `0fd97124e224eddc915748b709cbe6474df6f9f126fc4c3434f70b2b2b9908cd` |
| `docs/dev/patchbay/components/Notifications/README.md` | `ab3cf02033a825cfc336d446af261a9daf14cc9729db0ef18535ac40526ea6ff` |
| `docs/dev/patchbay/components/NotifySettings/README.md` | `40376f58c0bed8ac1b020f2fbd60b093e828f22931e511a50a4d6601f45cdbec` |
| `docs/dev/patchbay/components/Pagination/README.md` | `ff78f8aaa694da820c749fcf95aac7711b0e2c376b8b1e68349311b7df838d32` |
| `docs/dev/patchbay/components/Pill/README.md` | `d1151b2703fdc9c4c5e86729d207ec3176b74d45b3b55354d8682997cfd90fa2` |
| `docs/dev/patchbay/components/Popover/README.md` | `f885e7792d6bc4f0e3ad6e09e0f1b3da7ccbe9e43569f4f0e79cf44c9adb91c9` |
| `docs/dev/patchbay/components/PrintReport/README.md` | `4d8a02e157af692b4823287989dac335b10919afcc4d4d6982711d7eab1c1461` |
| `docs/dev/patchbay/components/ProfilePage/README.md` | `c09fde34ddafef6103f489c936759c8a155dc46549d759def6154d305a4b71ff` |
| `docs/dev/patchbay/components/Progress/README.md` | `7eb8ce861626302c79aa6235365fc4cbf62a45c1068b18577f06ce7fc4415aa5` |
| `docs/dev/patchbay/components/Prose/README.md` | `37652f61c153aab159c0084a76cfeda8317e0de4307be7ee654cc7a635b197cc` |
| `docs/dev/patchbay/components/QRCode/README.md` | `dd47418a9e2b1e749ac06109e2c4e7ae6dd48d51d6d0b14552203206d7cb3a64` |
| `docs/dev/patchbay/components/QueryFilter/README.md` | `815e8996e1bfdef3a82f081655098111c8ef44069335d2dc93a04f4173247317` |
| `docs/dev/patchbay/components/Rack/README.md` | `df303763c9979a5083c2577677a7a5ebc16f28a4870537c4f3b2c8a7698938ad` |
| `docs/dev/patchbay/components/Radio/README.md` | `e179fe669406d961a6f8c58f8c096fc915882a7ce9d91bf6ef9b2db2c5b0c83e` |
| `docs/dev/patchbay/components/Range/README.md` | `3f2116a836ff58779177dcd8ba5f1ecd6bafc67e5c754f8307ef733577e6618e` |
| `docs/dev/patchbay/components/Resizable/README.md` | `9e712398947490f6c3b6551599e385f35aca0c234c58a77e0f74905a2fea3f06` |
| `docs/dev/patchbay/components/Scrollbars/README.md` | `6b4e7694575796dc01158ef73fc191b9c805528d52fa50de6a5b9bf0e0705425` |
| `docs/dev/patchbay/components/Segmented/README.md` | `61cd83e1d5f86061f62161c02895c8ced0d13f6875c58bd630a531745517edfb` |
| `docs/dev/patchbay/components/Select/README.md` | `f41e8716af8c5862bfb7de53a701fd5aabeec5c874bb29462bb48da5e96c40f8` |
| `docs/dev/patchbay/components/SessionTimeout/README.md` | `df376b4eed237c7091029ae1f6be2fd81d3851f40011a89d31e5862e599d109a` |
| `docs/dev/patchbay/components/SettingsPage/README.md` | `f1fad8966455562e9ad1997b754fa119bc4d39702a4dae17fa32f0c3f86a6be6` |
| `docs/dev/patchbay/components/ShareDialog/README.md` | `2176fc75ab040ae71b98fca47b3fe80b6a08f18fc9f74a2153b8ed66ab50b09c` |
| `docs/dev/patchbay/components/ShareLink/README.md` | `36b42b94b5eac17e120ed3eefdf5eea6e391f03c81bde737b9063dbc13ec6917` |
| `docs/dev/patchbay/components/Shortcuts/README.md` | `3a5c0ce5559b7a3f134230f04024a3690dd2943bffc2ae53b961a47be0c1bb92` |
| `docs/dev/patchbay/components/SignIn/README.md` | `034ab3086ac22c9ffcf3fb16b06eb037f98e175f3aa8254df21e86da6df10b95` |
| `docs/dev/patchbay/components/SiteBanner/README.md` | `50c45aaf241fdad2006de02c19dd1c5682c2b759eeb140caf5ad27007f74410b` |
| `docs/dev/patchbay/components/SiteHeader/README.md` | `bc65f95353f211738b3ffd02785a37e0a833a2883a2c5771ac81e7db79453e57` |
| `docs/dev/patchbay/components/SkipLink/README.md` | `f427661129d3f9bcb983cd4a2529bbf63771149cb3b7172f5169f51938550ad2` |
| `docs/dev/patchbay/components/Sortable/README.md` | `5afd0fd92f0ab29f384c94307ddd035dec02efb196552ef4c3c1230126f6881c` |
| `docs/dev/patchbay/components/Sparkline/README.md` | `ac750f3f0d3b5d87fa32459ad5a106f782bd03b258a0ea816a3ef14579b17e6d` |
| `docs/dev/patchbay/components/StatTile/README.md` | `20b730d918c085d6a966a7e753ec3b04db8b05ed6d26af7205728a63f45e8a0a` |
| `docs/dev/patchbay/components/StatusPage/README.md` | `4a32ac58b8128b1bbb231249690c156b3062f0010d4a44b4f1fcefaa04e55000` |
| `docs/dev/patchbay/components/Steps/README.md` | `038a075b02838623fd7f94dfbdc971438e6088df5be68d55d9c730ed5dd5ea14` |
| `docs/dev/patchbay/components/StorageBar/README.md` | `0159a4923a62b16affafc00bbb75b2744dea5ee53adf75fa4ccb0cf2435414d2` |
| `docs/dev/patchbay/components/StorageRing/README.md` | `cd783e0999c1776c46cd43c65f99d5a3bb3e7015e773ad7597681342a28c70ce` |
| `docs/dev/patchbay/components/Switch/README.md` | `0c0ac8e3828ebbb2d67fbc0d83c8aab1cc1f2da9b7e50f08d37f7b15abe600e3` |
| `docs/dev/patchbay/components/TableTools/README.md` | `83579c16b85708f28b671ece1d6e845c9c936bafe334c7349c84173dd4bbe6c5` |
| `docs/dev/patchbay/components/Tabs/README.md` | `f6a0eb7afc869dfd34184c3f508175e05e82202f557a1f30dca25c09d14e7c04` |
| `docs/dev/patchbay/components/TagInput/README.md` | `bedcef09a00a83b96705e22e2c384da8128052e5acc5ed95de1277a4f2e7f677` |
| `docs/dev/patchbay/components/Terminal/README.md` | `c39e82567185aafd8d276aa89d5f2badb933b08e2896e74a05490ee5800ed9af` |
| `docs/dev/patchbay/components/TextInput/README.md` | `71325739bfece3292b280ac4a09f72f95d40482224d0b8045fe450778dc1b8d2` |
| `docs/dev/patchbay/components/TextUtils/README.md` | `ef72ff9496b0e558302e937745655a19d359d2115345788a590b5b9c4b335151` |
| `docs/dev/patchbay/components/ThemeSwitch/README.md` | `909fefdd8b006ad4d425619d9ffdaaf86e79b50648c554952e3158faf4b5fd49` |
| `docs/dev/patchbay/components/TimePicker/README.md` | `5e364545f57920af144af608bcc5b1576e0d23fc238a28680540e03579d6859b` |
| `docs/dev/patchbay/components/TimeRange/README.md` | `32baf3358f686c02e489d67c172e5d9751a6ce7751d86abab3bdf06f4c0567b0` |
| `docs/dev/patchbay/components/Timeline/README.md` | `49145d70749e5b240187a962eda1f0074eca4b0d7e8c197196538c78871bb31c` |
| `docs/dev/patchbay/components/Toast/README.md` | `762cef9394c181c0c11d35bd832ee0ef9e1b946d10cb15af0a0554e42f1b38a6` |
| `docs/dev/patchbay/components/Tooltip/README.md` | `a5dcb797d0c8ae563bfafc7f31e6324f32645b68836ac0b2ddb3a3fdad75455a` |
| `docs/dev/patchbay/components/TreeView/README.md` | `e5c9470fe81470728f8da3cdabe2b877f1ac89c3714e648ba149303413b6bbce` |
| `docs/dev/patchbay/components/UploadQueue/README.md` | `a1f33edc95d8b5f959a7913d48d73935c08ea88584461804135bf2bad1458e03` |
| `docs/dev/patchbay/components/VirtualList/README.md` | `0d8e1d8a2af921502e31e6617be275701f6d0d09391695ebece5f87581898c92` |
