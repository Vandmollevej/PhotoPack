package io.github.vandmollevej.photopack.net

/**
 * Everything that can go wrong between typing an address and being logged in, and after that while the app asks
 * PhotoPack for the library. The screens turn each one into a single plain sentence (`ui/LoginMessages.kt`), so nothing
 * here is a number or a technical word. [Unexpected] is only for what no other value stands for.
 */
enum class Problem {
    ServerEmpty,
    ServerPlainHttp,
    ServerInvalid,

    /** The QuickConnect ID does not exist, or its NAS has not told Synology where it is. */
    QuickConnectNotFound,

    /** The QuickConnect ID exists, but none of the addresses it gave can be reached directly. */
    NoDirectRoute,

    /** Nothing answered at the address: wrong address, no internet, or a closed port. */
    Unreachable,

    /** Something answered, but the phone does not trust its certificate. */
    CertificateNotTrusted,

    /** Something answered, but it is not a Synology DSM. */
    NotDsm,

    WrongCredentials,
    AccountDisabled,
    NoPermission,
    CodeRequired,
    WrongCode,
    TwoStepEnforced,
    IpBlocked,
    PasswordExpired,
    PasswordMustChange,

    /** DSM has ended the login: it timed out, or the user logged in somewhere else. */
    SessionEnded,

    /** DSM answered, but PhotoPack is not at its address: not installed, not switched on, or not what was expected. */
    PhotoPackMissing,

    /** DSM answered, but PhotoPack itself does not: the package is stopped or has crashed. */
    PhotoPackDown,

    /**
     * DSM's web server turned this phone away from PhotoPack. The package lets only the home network in for now
     * (`spk/package/nginx/photopack-dsm.conf`); a package that is not installed may be answered the same way.
     */
    HomeNetworkOnly,

    /** PhotoPack could not ask DSM whether the login is good. */
    LoginCheckFailed,

    /** PhotoPack answered with an error of its own. */
    ServerFailed,

    /** PhotoPack speaks an older version of the API than this app does: the package on the NAS must be updated. */
    ServerTooOld,

    /** PhotoPack speaks a newer version of the API than this app does: the app must be updated. */
    ServerTooNew,

    /** PhotoPack speaks another version of the API than this app does, and which of the two is older cannot be told. */
    ServerVersion,

    /**
     * PhotoPack is there and answers, but is still reading a folder for the first time (`reading` on the folder), so the
     * photos that have come are only a part of the library, or none yet. Not a mistake: it passes by itself.
     */
    StillReading,

    /** DSM answered with an error that has no sentence of its own. */
    DsmError,
    Unexpected,
}
