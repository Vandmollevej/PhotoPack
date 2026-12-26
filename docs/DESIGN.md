# Design sources

Nothing in PhotoPack is invented. Every colour, size and shape comes from one of these sources, or is marked as a placeholder.

## Colours (only these four, light theme only)

| Name | Value | Source |
|------|-------|--------|
| Cream | `#F9F2E6` | Mailpack theme (measured in the Mailpack logo) |
| Royal blue | `#0255C9` | Mailpack theme |
| Brown | `#62200C` | Mailpack theme |
| Edge | `#E0D0C0` | Mailpack theme |

Checked on 2026-12-25 against the Mailpack logo itself (1254 x 1254 pixels, measured on the solid pixels): cream (`#F9F2E6`) and royal blue (`#0255C9`) occur in it exactly, brown (`#62200C`) occurs exactly in a few hundred pixels (the text on the leather band), and the edge colour is within 4.5 (of 441) of a common logo colour. The logo is a shaded picture with more than 100,000 colours, so the four values are the base colours of its parts, not the only colours in it.

## Placeholders (to be replaced when the owner decides)

- Package icon: a blue square with a cream circle, drawn only with the colours above.
- Icons in the apps: Material Symbols on both platforms (the owner's choice, 2026-12-26), outlined, weight 400, not filled, 24 px. Each is embedded as a vector path in `ui/Symbols.kt`, so nothing is fetched at run time. Which symbol stands for which function is a placeholder choice. Material Symbols are made by Google and licensed under the Apache License 2.0 (<https://github.com/google/material-design-icons>).

## Mobile app placeholders (sizes and shapes were not specified)

The first version of the shell uses simple placeholders. Replace them when the owner decides.

- Footer buttons: round (pill) buttons, 96 dp wide and 44 dp high, 12 dp apart, 16 dp from the screen edge. Selected: blue with cream text. Not selected: cream with an edge-coloured border and brown text.
- Camera button: a round 64 dp button, blue with a cream ring, at the bottom right.
- Burger button: a round 44 dp button with three brown bars, above the footer buttons.
- Menu window: opens from the right side, leaves a strip on the left (the width of the footer buttons) so the buttons stay visible. Settings has a fixed blue round placeholder at the bottom right of the window.
- No icon sets yet: the shapes above are drawn with plain boxes. SF Symbols (iPhone) and Material Symbols (Android) will be used as marked placeholders when icons are needed.
- Screens opened from the burger menu (Sharing, Shared items, Geotags, People, Face training): empty until each is built. Each covers the whole app and shows only a back button and its title, side by side at the top, inside the safe area (clear of the status bar and the home indicator), on cream. The back button is a round 44 dp button like the burger button: an edge-coloured ring with the brown Material Symbols arrow. The title is plain brown text. No bar colour, line or shadow.
- App identifier `io.github.vandmollevej.photopack` is a placeholder (see `OPEN-DECISIONS.md`).

## Photo overview placeholders

- Each photo is drawn as an empty frame in the edge colour, in its real shape, until its thumbnail has come from the server, and stays an empty frame when the server has none (a video, a format it cannot read). The thumbnail fills the frame (cropped to fit). A marked photo gets a 3 dp blue border.
- Sections are one per day, with the date as plain brown text. Three columns, 4 dp between the frames; one column in the detail view.
- The view button at the top right is a pill with the name of the current view (Squares, Actual size, Adapted, Detail). No icon design exists yet.
- The plus above the footer buttons is a bare blue "+" without background, as wide and high as a footer button. It has no action yet.
- Holding a finger on a photo marks it. A tap marks or unmarks once something is marked.

## Login screen placeholders

- Fields in this order: the server (a QuickConnect ID or an address), the DSM user name, the password. A fourth field for the code appears only when DSM asks for it. One button below logs in.
- Plain text fields and one button of the platform, in the four colours. No logo, picture or other element until the owner decides.
- Under the fields, the box "Remember me on this device" (ticked to begin with) is the platform's own checkbox (Material), with the label in the same brown text as the other lines. Ticked it is blue with a cream tick; not ticked it has the edge-coloured frame that an unselected footer button has. It has no colour, size or shape of its own, and it looks the same when it is disabled while the app connects, as the fields do.
- Messages are one plain sentence per case, with no error numbers (a wrong password, a blocked address, a code that is required or wrong, two-step verification that DSM demands but the user has not set up, a server that cannot be found).
- Log out is a plain text line at the end of the list in the menu window, as a placeholder until Settings exists.
- The login uses the platform's standard text fields with the four colours (a blue frame when a field is in use, the edge colour otherwise, brown text) and one pill-shaped button like the footer buttons. Messages are brown text and nothing else: there is no red.

## Photos from the server placeholders

- While the photos are being read, the Photos tab shows the plain brown line "Loading photos…" in the middle. When the user has no folder, or the folders hold no photos, it says that in one plain brown sentence instead.
- When something goes wrong (the server cannot be reached, PhotoPack is not installed or not running on the NAS, DSM could not check the login), the Photos tab says what in one plain brown sentence in the middle, and has the pill button "Try again" below it. The sentence is never empty and never looks like a library without photos.
- When the failure comes after photos have already arrived, they stay, and the same sentence and button are shown above them, to the left of the view button.
- The buttons use the pill of the footer buttons (blue, cream text), as the login button does. Nothing new in colour, size or shape.
