// PhotoPack mobile apps (Android and iPhone), one Gradle build:
//   :shared     all screens, theme and texts (Compose Multiplatform, compiled for Android and iOS)
//   :androidApp the Android app
// The iPhone app is app/iosApp (the Xcode project is generated from project.yml with XcodeGen).
rootProject.name = "PhotoPack"

pluginManagement {
    repositories {
        google()
        mavenCentral()
        gradlePluginPortal()
    }
}

dependencyResolutionManagement {
    repositories {
        google()
        mavenCentral()
    }
}

include(":shared")
include(":androidApp")
