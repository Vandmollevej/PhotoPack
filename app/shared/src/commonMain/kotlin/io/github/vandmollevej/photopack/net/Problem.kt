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

    /** DSM answered with an error that has no sentence of its own. */
    DsmError,
    Unexpected,
}
