# Banner generator

Regenerates `docs/assets/banner-light.png` (Paper theme) and `banner-dark.png` (Darkroom theme), the images at the top of the README.

```sh
bash scripts/banner/run.sh        # needs docker and make (from WSL or Linux)
```

It builds the images as `loom:banner` and `loom-sync:banner`, starts the isolated e2e stack as compose project `loom-banner` (no published ports, link previews from the test fixtures, so nothing touches the network), creates three throwaway admins (`banner`, `Sam`, `Ines`), and runs `banner.spec.mjs` in the Playwright container. The spec signs in, seeds a board through the canvas's own store (notes, arrows, a generated picture uploaded through the picker, a pasted `journal.example` link), opens it as Sam and Ines so their cursors show, and screenshots a 1600x560 region. The stack is removed afterwards.

To change the board, edit `NOTES` and the geometry in `banner.spec.mjs`. Keep each PNG near 400 KB.
