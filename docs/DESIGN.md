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

## Logo

The logo is the owner's own picture, `assets/logo/photopack-logo.png` (1254 x 1254, transparent background), used unchanged and only scaled:

- iPhone app icon: flattened on cream (`#F9F2E6`, no alpha channel, as App Store Connect demands), centred, at 76 % of the icon so the whole logo stays inside the rounded mask of iOS. No shadow and no effect.
- Android: adaptive icon with the logo inside the 66 dp safe circle of the 108 dp canvas on a cream background; the older PNG icons show the central 72 dp of the same picture.
- Synology package: `PACKAGE_ICON.PNG` (72 px) and `PACKAGE_ICON_256.PNG` (256 px), transparent.
- Login screen: at the top, 96 dp wide (the width of a footer button, the smallest existing size where the lettering can be read).
- Web: `server/web/static/` holds `logo.png`, `favicon.ico` and `apple-touch-icon.png` for the pages the server will serve.
- `scripts/ci/test_icons.py` checks sizes, the missing alpha channel and the cream corner of the iPhone icon.

## Placeholders (to be replaced when the owner decides)

- Icons in the apps: Material Symbols on both platforms (the owner's choice, 2026-12-26), outlined, weight 400, not filled, 24 px. Each is embedded as a vector path in `ui/Symbols.kt`, so nothing is fetched at run time. Which symbol stands for which function is a placeholder choice. Material Symbols are made by Google and licensed under the Apache License 2.0 (<https://github.com/google/material-design-icons>).

## Mobile app placeholders (sizes and shapes were not specified)

The first version of the shell uses simple placeholders. Replace them when the owner decides.

- Footer buttons (Photos, Albums, Delte) and the burger button: round buttons, all 44 dp, with only an icon in the middle (Material Symbols, 24 dp) and nothing written on them. 12 dp apart, 16 dp from the screen edge, the burger button on top. Selected: blue with a cream icon. Not selected: cream with an edge-coloured ring and a brown icon. The name of each is only for screen readers (VoiceOver, TalkBack). Icons: `menu` (burger), `photo_library` (Photos), `photo_album` (Albums), `group` (Delte).
- Camera button: a round 64 dp button, blue, with the cream Material Symbols `photo_camera` (28 dp, the size of the ring it replaces), at the bottom right.
- Burger menu: a box in the middle of the screen, inside the safe area (clear of the status bar and the home indicator), cream with a 1 dp edge-coloured border and square corners, 24 dp padding. It holds the six items as round 44 dp icon buttons (ring, brown icon), 12 dp apart, two in each of three rows, with nothing written on them: Sharing (`share`), Shared items (`folder_shared`), Geotags (`location_on`), People (`person`), Face training (`face`) and Log out (`logout`). A touch anywhere outside the box, the footer included, closes it, and so does choosing an item. Nothing is dimmed behind it, because no colour or transparency for that has been given. Settings has no place in the box until it exists.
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
- Plain text fields and one button of the platform, in the four colours. The logo stands at the top, centred, above the first field (see Logo). No other picture or element until the owner decides.
- Under the fields, the box "Remember me on this device" (ticked to begin with) is the platform's own checkbox (Material), with the label in the same brown text as the other lines. Ticked it is blue with a cream tick; not ticked it has the edge-coloured frame that an unselected footer button has. It has no colour, size or shape of its own, and it looks the same when it is disabled while the app connects, as the fields do.
- Messages are one plain sentence per case, with no error numbers (a wrong password, a blocked address, a code that is required or wrong, two-step verification that DSM demands but the user has not set up, a server that cannot be found).
- Log out is the last of the six round icon buttons in the burger menu box (the `logout` symbol), as a placeholder until Settings exists.
- The login uses the platform's standard text fields with the four colours (a blue frame when a field is in use, the edge colour otherwise, brown text) and one pill-shaped button like the footer buttons. Messages are brown text and nothing else: there is no red.

## Photos from the server placeholders

- While the photos are being read, the Photos tab shows the plain brown line "Loading photos…" in the middle. When the user has no folder, or the folders hold no photos, it says that in one plain brown sentence instead.
- When something goes wrong (the server cannot be reached, PhotoPack is not installed or not running on the NAS, the web server of DSM turns the phone away, the package and the app are of different versions, DSM could not check the login), the Photos tab says what in one plain brown sentence in the middle, and has the pill button "Try again" below it. The sentence is never empty and never looks like a library without photos, and it holds no number or technical word. The same sentence and button are shown while PhotoPack is still reading a folder for the first time (the server says `reading` on the folder): in the middle when no photo has come yet, and above the photos that have, as for any failure after photos.
- When the failure comes after photos have already arrived, they stay, and the same sentence and button are shown above them, to the left of the view button.
- The buttons use the pill of the footer buttons (blue, cream text), as the login button does. Nothing new in colour, size or shape.

## Page of a link placeholders

- The four colours only, the system font, three columns with 4 px between (as the photo overview), pill buttons 44 px high (as the footer buttons), at most 1000 px wide (the large thumbnail). No logo, icons or scripts.

## Geotags screen placeholders (requirements R61 and R66)

Nothing here is new: every element is one the app already has, used in the same way, and each is a placeholder until the owner decides.

- The screen is the frame of the burger menu's screens (back button and title at the top). Back goes one step up: from the date picker or the place chooser to the photos of a place, from there to the list of places, and from the list out of the screen.
- The list of places: one row per country, in brown text on cream: the name, and below it the number of photos and the dates of the oldest and the newest ("1234 photos · 2019-07-01 – 2019-07-20"); a line in the edge colour under each row. The last row is "No place": the photos that have no position, or a position at sea. No map, because a map needs picture tiles from an outside service.
- The photos of a place: the photo overview of the Photos tab, in squares, with the marking of the Photos tab (hold a finger on a photo, then tap). Above it, two framed pills like the one that changes the view: the period (a tap opens the date picker; the pill shows the days, or "All time") and, when the country has cities, the place (every tap goes to the next one: "All places" and then each city; the period stays).
- The period (the owner chose a start date and an end date): the platform's date range picker, one tap for the first day and one for the last (one tap alone is one day), in the four colours (brown text on cream, the chosen days in blue with cream text, the days between in the edge colour). It has no text input mode, because that would need more colours. Under it the pills "Cancel", "All time" (takes the period away) and "OK".
- Below the photos, the pills of the app (blue, cream text): "Select all", and, when photos are marked, "Set place", "Remove place" and "Reset place" (back to what the file says). After a change, lines say how many photos were changed, how many photo files were written and how many could not be, and an "Undo" pill takes it back (the files too).
- "Set place": the text field of the login screen to search a city by its name (the cities found as brown lines, the chosen one in blue; "No city found." when there is none), and, while the field is empty, the list of countries in the same way, with the field for the name of a place (optional). A blue line says what is chosen. For a city, a check box (blue when on, edge colour when off, on to begin with, as the owner chose) "Also write the place into the photo files" with a plain line under it that says only JPEG files are changed, and only where PhotoPack may write. The pills "Cancel" and "Save".
- Colours: only the four of the app, and at most two in a block. Sizes: the app's own (16 dp at the edge, 44 dp pills, 40 dp framed pills, 12 dp and 8 dp between things).

## People and Face training placeholders

The owner has said what these two screens are for (requirement R47: people as faces cut out of the photos, a training that shows the faces that nobody has named one at a time, with a question mark in front of the face) and which icon set to use (Material Symbols). He has not said how they look. Everything below is made from what the app already has, and is a placeholder:

- **People:** the people as round pictures of their faces, three in a row, with the name under each (brown, one line), the named people first. A group of faces that nobody has named is called "Unnamed". At the top, a blue pill "Who is this?" opens Face training, and while the photos are being read a plain line says how far it has come. While the server downloads the face models (once, after an administrator switches face recognition on) the same place says it in brown text and shows "n of 39 MB downloaded"; when the download failed it says so, and an administrator also sees why, with the blue pill "Try again" (Face training shows the same notice instead of its questions). A tap on a person opens the person: the photos of the person in the photo overview (squares, by day), or the faces of the person in four columns, where a tap on a face (it gets the 3 dp blue frame that a marked photo has) offers a blue pill "Not [name]", the quiet pills "Not a face" and "Cancel". A quiet pill "Rename" (96 dp wide, as a footer button) opens the field for a new name with a blue "Save" pill.
- **Face training:** the clearest face of the group as a large circle (70 % of the width, at most 420 dp, the width that the login screen's text already uses) with the Material Symbol `question_mark` in a blue circle (44 dp, the size of a round button) at its lower right corner; the other faces of the group as small circles (44 dp) in a row under it; then "Who is this?" and the number of photos. Under that, one blue pill with the name for each person that the group looks like (a tap says yes), each with a round button with the Material Symbol `close` (a tap says no); a field for a name with a blue "Save" pill under it; and two quiet pills, "Skip" and "Not a face" (cream with a frame in the edge colour, as a footer button that is not selected).
- **No new colour, size, shape or effect:** the four colours of `PhotoPackColors`, the pill of the footer buttons, the frame in the edge colour that waits for a picture, the colours of the fields of the login, and the spaces 4, 12 and 16 dp that are in use. The two new Material Symbols (`question_mark`, `close`) are embedded as vector paths in `ui/PeopleSymbols.kt`, from Google's repository (Apache License 2.0), like those in `ui/Symbols.kt`.
- **Not decided:** the real design of both screens, where the administrator chooses which folders are read for faces (the server has it: `/admin/people`; the app only has the button "Turn on face recognition" for all folders), and what the "face with a question mark" looks like (here it is the face itself with the question mark in front of it).
