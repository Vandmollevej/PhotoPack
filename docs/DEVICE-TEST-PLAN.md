# Device test plan

Nothing in the apps has been run on a real phone yet. CI only compiles the Android debug app and the iPhone framework. Before trusting a feature, check it on a real device and write the result next to it.

## Android (debug app from the CI artifact `photopack-android-debug`)

1. Install the APK. Open the app. Expect a cream screen with three round buttons stacked at the bottom left (Photos, Albums, Delte), a burger button above them and a round camera button at the bottom right.
2. Tap the burger button. Expect a window that opens from the right, covers everything except the strip with the buttons, and shows Sharing, Shared items, Geotags, People and Face training, with a round Settings placeholder at the bottom right. Tap the burger again to close it.
3. Tap the three footer buttons. Expect the selected button to turn blue.

## iPhone (simulator build from CI; a real iPhone needs signing)

1. Build the Xcode project: `cd app/iosApp && xcodegen generate`, then run it in a simulator. Expect the same screens as on Android.
2. CI already builds the Xcode project for the simulator without signing. Running it on a real iPhone needs signing, which the owner provides.

## Still to test on devices when they are built

- Sync of originals with metadata, and removal from the phone (iOS always asks for confirmation; Android can be fully automatic with the "Media management apps" access).
- Long press to select photos and to edit the footer, with vibration.
- Camera: photos taken in the app stay in the app.

## First launch of the TestFlight build (on a real iPhone, ideally one with a 120 Hz screen)

CI can only look inside the archive. Nothing has been run on a phone yet, so the first thing to check is that the app starts.

1. The app opens without stopping. (A crash at start on a Pro model of the iPhone would mean the key `CADisableMinimumFrameDurationOnPhone` is missing.)
2. The three buttons say Photos, Albums and Delte, and the burger menu shows its texts. (Empty or missing texts would mean the Compose resources were not copied into the app.)
3. Hold a finger on a photo frame: it is marked, and a plus appears above the buttons. The button at the top right steps through the four views.

## Login (first build that has it)

Do this on the real iPhone (and later on an Android phone) with the owner's own DSM. Nothing is changed on the NAS: it is only a login.

1. The app opens on the login screen: three fields (server, user name, password) and a button.
2. Type the domain name of the NAS (with its port, for example `:5001`, unless DSM is reached on 443) and a DSM user: the app shows that it is working and then the app itself (the photos are checked in the next section).
3. Close the app completely and open it again: it logs in by itself. In the menu, "Log out" brings the login screen back with the server and user name filled in.
4. A wrong password: one plain sentence, no numbers. The field is empty again.
5. A user with two-step verification: the code field appears and the sentence asks for the code. A wrong code is told. A right code logs in. After that, closing and opening the app does not ask for the code again (DSM remembers the phone: see DSM, Personal, Security, Trusted devices).
6. Turn on airplane mode and open the app: the login screen says that the server cannot be reached, and a button press with an empty password field works again when the connection is back.
7. A QuickConnect ID instead of the domain name: write down what happens (it is expected to work when the NAS has a domain name or DDNS that the lookup returns, and to say that the NAS cannot be reached directly when it does not).
8. An IP address instead of the domain name: the certificate message appears (that is expected).

## Photos from the NAS (first build that has them)

Needs the PhotoPack package on the NAS (`NAS-TEST-PLAN.md`) with at least one folder attached, and a DSM user who may read it. Nothing is changed on the NAS: the app only reads.

1. After the login the Photos tab says "Loading photos…" and then shows the photos from the NAS, newest first, one section per day. Thumbnails appear in the frames while scrolling. Write down how long the first screen takes, and how it feels with several thousand photos.
2. The button at the top right steps through the four views. Squares are cut square, the other views keep the shape of each photo, and the one-column view is sharp.
3. A video or a photo in a format the server cannot read (HEIC, RAW) stays an empty frame. That is expected for now.
4. A second DSM user who may not read the private folder does not see its photos or its folder, not even as empty frames.
5. Airplane mode, then open the app (or press Try again): one plain sentence says that the server cannot be reached, with the button "Try again". Back online, the button reads the photos again. It must never look like a library without photos.
6. Stop the PhotoPack package in Package Center and open the app: DSM still answers, so the sentence says that PhotoPack does not answer. Uninstall it: the sentence says that PhotoPack is not there.
7. Log in at DSM from a browser as the same user and then log out there, or wait for the DSM session to time out, and then scroll: the app logs in again by itself with the remembered password (the photos may flash once).
8. Scroll fast through many photos: the app does not stop, and does not use more and more memory.
