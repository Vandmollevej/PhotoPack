package io.github.vandmollevej.photopack.ui

import io.github.vandmollevej.photopack.net.Problem
import io.github.vandmollevej.photopack.resources.Res
import io.github.vandmollevej.photopack.resources.problem_account_disabled
import io.github.vandmollevej.photopack.resources.problem_certificate
import io.github.vandmollevej.photopack.resources.problem_code_required
import io.github.vandmollevej.photopack.resources.problem_dsm_error
import io.github.vandmollevej.photopack.resources.problem_home_network_only
import io.github.vandmollevej.photopack.resources.problem_ip_blocked
import io.github.vandmollevej.photopack.resources.problem_login_check_failed
import io.github.vandmollevej.photopack.resources.problem_no_direct_route
import io.github.vandmollevej.photopack.resources.problem_no_permission
import io.github.vandmollevej.photopack.resources.problem_not_dsm
import io.github.vandmollevej.photopack.resources.problem_password_expired
import io.github.vandmollevej.photopack.resources.problem_password_must_change
import io.github.vandmollevej.photopack.resources.problem_photopack_down
import io.github.vandmollevej.photopack.resources.problem_photopack_missing
import io.github.vandmollevej.photopack.resources.problem_quickconnect_not_found
import io.github.vandmollevej.photopack.resources.problem_server_empty
import io.github.vandmollevej.photopack.resources.problem_server_failed
import io.github.vandmollevej.photopack.resources.problem_server_invalid
import io.github.vandmollevej.photopack.resources.problem_server_plain_http
import io.github.vandmollevej.photopack.resources.problem_server_too_new
import io.github.vandmollevej.photopack.resources.problem_server_too_old
import io.github.vandmollevej.photopack.resources.problem_server_version
import io.github.vandmollevej.photopack.resources.problem_session_ended
import io.github.vandmollevej.photopack.resources.problem_still_reading
import io.github.vandmollevej.photopack.resources.problem_two_step_enforced
import io.github.vandmollevej.photopack.resources.problem_unexpected
import io.github.vandmollevej.photopack.resources.problem_unreachable
import io.github.vandmollevej.photopack.resources.problem_wrong_code
import io.github.vandmollevej.photopack.resources.problem_wrong_credentials
import org.jetbrains.compose.resources.StringResource

/** The one plain sentence that tells the user what went wrong. There is one for every [Problem]. Used by the login and by the library. */
internal fun Problem.sentence(): StringResource = when (this) {
    Problem.ServerEmpty -> Res.string.problem_server_empty
    Problem.ServerPlainHttp -> Res.string.problem_server_plain_http
    Problem.ServerInvalid -> Res.string.problem_server_invalid
    Problem.QuickConnectNotFound -> Res.string.problem_quickconnect_not_found
    Problem.NoDirectRoute -> Res.string.problem_no_direct_route
    Problem.Unreachable -> Res.string.problem_unreachable
    Problem.CertificateNotTrusted -> Res.string.problem_certificate
    Problem.NotDsm -> Res.string.problem_not_dsm
    Problem.WrongCredentials -> Res.string.problem_wrong_credentials
    Problem.AccountDisabled -> Res.string.problem_account_disabled
    Problem.NoPermission -> Res.string.problem_no_permission
    Problem.CodeRequired -> Res.string.problem_code_required
    Problem.WrongCode -> Res.string.problem_wrong_code
    Problem.TwoStepEnforced -> Res.string.problem_two_step_enforced
    Problem.IpBlocked -> Res.string.problem_ip_blocked
    Problem.PasswordExpired -> Res.string.problem_password_expired
    Problem.PasswordMustChange -> Res.string.problem_password_must_change
    Problem.SessionEnded -> Res.string.problem_session_ended
    Problem.PhotoPackMissing -> Res.string.problem_photopack_missing
    Problem.PhotoPackDown -> Res.string.problem_photopack_down
    Problem.HomeNetworkOnly -> Res.string.problem_home_network_only
    Problem.LoginCheckFailed -> Res.string.problem_login_check_failed
    Problem.ServerFailed -> Res.string.problem_server_failed
    Problem.ServerTooOld -> Res.string.problem_server_too_old
    Problem.ServerTooNew -> Res.string.problem_server_too_new
    Problem.ServerVersion -> Res.string.problem_server_version
    Problem.StillReading -> Res.string.problem_still_reading
    Problem.DsmError -> Res.string.problem_dsm_error
    Problem.Unexpected -> Res.string.problem_unexpected
}
