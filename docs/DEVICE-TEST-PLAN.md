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
