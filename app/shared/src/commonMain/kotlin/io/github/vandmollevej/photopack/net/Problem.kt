package io.github.vandmollevej.photopack.net

/**
 * Everything that can go wrong between typing an address and being logged in. The screens turn each one into a
 * single plain sentence, so nothing here is a number or a technical word.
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

    /** PhotoPack could not ask DSM whether the login is good. */
    LoginCheckFailed,

    /** PhotoPack answered with an error of its own. */
    ServerFailed,

    /** PhotoPack speaks another version of the API than this app does. */
    ServerVersion,

    /** DSM answered with an error that has no sentence of its own. */
    DsmError,
    Unexpected,
}
