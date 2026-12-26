package io.github.vandmollevej.photopack.ui

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.safeDrawingPadding
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.selection.toggleable
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Checkbox
import androidx.compose.material3.CheckboxDefaults
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.OutlinedTextFieldDefaults
import androidx.compose.material3.Text
import androidx.compose.material3.minimumInteractiveComponentSize
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.input.KeyboardCapitalization
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.text.input.VisualTransformation
import androidx.compose.ui.unit.dp
import io.github.vandmollevej.photopack.net.LoginForm
import io.github.vandmollevej.photopack.net.LoginPhase
import io.github.vandmollevej.photopack.net.LoginUiState
import io.github.vandmollevej.photopack.resources.Res
import io.github.vandmollevej.photopack.resources.login_account
import io.github.vandmollevej.photopack.resources.login_button
import io.github.vandmollevej.photopack.resources.login_code
import io.github.vandmollevej.photopack.resources.login_password
import io.github.vandmollevej.photopack.resources.login_remember
import io.github.vandmollevej.photopack.resources.login_server
import io.github.vandmollevej.photopack.resources.login_working
import io.github.vandmollevej.photopack.theme.PhotoPackColors
import org.jetbrains.compose.resources.StringResource
import org.jetbrains.compose.resources.stringResource

// UNSPECIFIED: no look has been given for the login yet. Plain text fields, the platform's checkbox and one button, in the
// four colours, and nothing else (see docs/DESIGN.md).

/**
 * The login: the server (a QuickConnect ID or an address), the DSM user name and the password, and a fourth field for
 * the code when DSM asks for one. Under them the box "Remember me on this device" (ticked to begin with). One sentence
 * says what went wrong, or what is being done.
 */
@Composable
fun LoginScreen(state: LoginUiState, onChange: (LoginForm) -> Unit, onSubmit: () -> Unit) {
    Box(Modifier.fillMaxSize().background(PhotoPackColors.Cream).safeDrawingPadding()) {
        if (state.phase == LoginPhase.Starting) {
            Text(
                stringResource(Res.string.login_working),
                color = PhotoPackColors.Brown,
                modifier = Modifier.align(Alignment.Center),
            )
            return@Box
        }
        val editable = state.phase == LoginPhase.Form
        val form = state.form
        Column(
            Modifier
                .align(Alignment.Center)
                .widthIn(max = 420.dp)
                .fillMaxWidth()
                .verticalScroll(rememberScrollState())
                .padding(24.dp),
            verticalArrangement = Arrangement.spacedBy(16.dp),
        ) {
            PhotoPackLogo(Modifier.align(Alignment.CenterHorizontally))
            LoginField(
                value = form.server,
                onValueChange = { onChange(form.copy(server = it)) },
                label = Res.string.login_server,
                enabled = editable,
                keyboardType = KeyboardType.Uri,
            )
            LoginField(
                value = form.account,
                onValueChange = { onChange(form.copy(account = it)) },
                label = Res.string.login_account,
                enabled = editable,
                keyboardType = KeyboardType.Text,
            )
            LoginField(
                value = form.password,
                onValueChange = { onChange(form.copy(password = it)) },
                label = Res.string.login_password,
                enabled = editable,
                keyboardType = KeyboardType.Password,
                hidden = true,
                imeAction = if (state.needsCode) ImeAction.Next else ImeAction.Done,
                onDone = onSubmit,
            )
            if (state.needsCode) {
                LoginField(
                    value = form.code,
                    onValueChange = { onChange(form.copy(code = it)) },
                    label = Res.string.login_code,
                    enabled = editable,
                    keyboardType = KeyboardType.NumberPassword,
                    imeAction = ImeAction.Done,
                    onDone = onSubmit,
                )
            }
            RememberBox(
                checked = form.remember,
                enabled = editable,
                onCheckedChange = { onChange(form.copy(remember = it)) },
            )
            if (state.phase == LoginPhase.Working) {
                Text(stringResource(Res.string.login_working), color = PhotoPackColors.Brown)
            }
            state.problem?.let { Text(stringResource(it.sentence()), color = PhotoPackColors.Brown) }
            LoginButton(enabled = editable, onClick = onSubmit)
        }
    }
}

@Composable
private fun LoginField(
    value: String,
    onValueChange: (String) -> Unit,
    label: StringResource,
    enabled: Boolean,
    keyboardType: KeyboardType,
    hidden: Boolean = false,
    imeAction: ImeAction = ImeAction.Next,
    onDone: () -> Unit = {},
) {
    val brown = PhotoPackColors.Brown
    OutlinedTextField(
        value = value,
        onValueChange = onValueChange,
        label = { Text(stringResource(label)) },
        singleLine = true,
        enabled = enabled,
        visualTransformation = if (hidden) PasswordVisualTransformation() else VisualTransformation.None,
        keyboardOptions = KeyboardOptions(
            capitalization = KeyboardCapitalization.None,
            autoCorrectEnabled = false,
            keyboardType = keyboardType,
            imeAction = imeAction,
        ),
        keyboardActions = KeyboardActions(onDone = { onDone() }),
        colors = OutlinedTextFieldDefaults.colors(
            focusedTextColor = brown,
            unfocusedTextColor = brown,
            disabledTextColor = brown,
            focusedContainerColor = PhotoPackColors.Cream,
            unfocusedContainerColor = PhotoPackColors.Cream,
            disabledContainerColor = PhotoPackColors.Cream,
            cursorColor = PhotoPackColors.RoyalBlue,
            focusedBorderColor = PhotoPackColors.RoyalBlue,
            unfocusedBorderColor = PhotoPackColors.Edge,
            disabledBorderColor = PhotoPackColors.Edge,
            focusedLabelColor = PhotoPackColors.RoyalBlue,
            unfocusedLabelColor = brown,
            disabledLabelColor = brown,
        ),
        modifier = Modifier.fillMaxWidth(),
    )
}

/**
 * "Remember me on this device": the platform's checkbox with the label next to it, and the whole line is one switch (so
 * a screen reader reads it as a checkbox with its label). Ticked it is blue with a cream tick; not ticked it has the
 * edge-coloured frame of an unselected button. The disabled colours are the same, as those of the fields are.
 * A checkbox that does not handle taps itself has no room around it, so it is given the platform's own size for a
 * touch target, which is also the space between it and the label (the same as a checkbox that handles its own taps).
 */
@Composable
private fun RememberBox(checked: Boolean, enabled: Boolean, onCheckedChange: (Boolean) -> Unit) {
    Row(
        Modifier
            .fillMaxWidth()
            .toggleable(value = checked, enabled = enabled, role = Role.Checkbox, onValueChange = onCheckedChange),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Checkbox(
            checked = checked,
            onCheckedChange = null,
            modifier = Modifier.minimumInteractiveComponentSize(),
            enabled = enabled,
            colors = CheckboxDefaults.colors(
                checkedColor = PhotoPackColors.RoyalBlue,
                uncheckedColor = PhotoPackColors.Edge,
                checkmarkColor = PhotoPackColors.Cream,
                disabledCheckedColor = PhotoPackColors.RoyalBlue,
                disabledUncheckedColor = PhotoPackColors.Edge,
                disabledIndeterminateColor = PhotoPackColors.RoyalBlue,
            ),
        )
        Text(stringResource(Res.string.login_remember), color = PhotoPackColors.Brown)
    }
}

@Composable
private fun LoginButton(enabled: Boolean, onClick: () -> Unit) {
    PillButton(Res.string.login_button, onClick, Modifier.fillMaxWidth(), enabled)
}
