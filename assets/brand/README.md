# Tendril vine logo

`tendril-vine.png` is the optional transparent 1254 × 1254 detailed illustration. The application logo is generated from the shape contours in `tools/brandassets/main.go`.

The application mark is a compact green USB trident: broad central stem, triangle, circular and square ends, with one restrained leaf. It uses flat fills, clear negative space and transparent backgrounds so the silhouette stays legible at small sizes. `tendril-vine.png` remains available for illustration use.

Application assets are generated from the same vector shapes:

- `internal/presence/assets/tendril-32.png`: transparent Ubuntu tray image; Windows uses the matching multiresolution `tendril.ico`.
- `internal/dashboard/web/tendril-logo.png` and `local/tendril-logo.png`: matching 256 × 256 dashboard marks.
- Matching `web/favicon.png` and `local/favicon.png`: 32 × 32 browser icons.

Keep the matching web/local filenames because both dashboard modes share the static-asset allowlist. Preserve transparency and the existing GUI-subsystem build requirements when replacing the artwork. Android's local dashboard uses this mark; its compact Termux notification retains the add-on's own small icon.


## Small application mark

The source of truth is the shape contours in `tools/brandassets/main.go`;
`tendril-small.svg` is a generated, editable reference and is overwritten by
regeneration. Run `go run ./tools/brandassets` from the repository root to
regenerate the SVG, 16, 20, 24, 32, 48, 64, 128 and 256 px PNGs, dashboard marks, favicons,
presence images and multiresolution ICO. The same vector shapes generate every
size; do not use a crop of the detailed illustration for small assets.

`scripts/build-windows.ps1` embeds icon groups and ProductName/FileDescription/
FileVersion in each executable, including background services and the MCP host.
Resources are generated for the selected architecture and ignored in Git.
Direct `go build` without that resource step is not a branded Windows package.
Start Menu shortcuts reference their own executable icon; Linux entries install
a hicolor icon. Android Termux notifications use its built-in USB small glyph
and a Tendril image/title in the expanded notification. Changing the Android
application/status icon itself requires a native companion APK.
