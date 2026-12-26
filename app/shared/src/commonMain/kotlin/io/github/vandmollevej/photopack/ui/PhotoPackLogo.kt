package io.github.vandmollevej.photopack.ui

import androidx.compose.foundation.Image
import androidx.compose.foundation.layout.size
import androidx.compose.runtime.Composable
import androidx.compose.ui.Modifier
import androidx.compose.ui.unit.dp
import io.github.vandmollevej.photopack.resources.Res
import io.github.vandmollevej.photopack.resources.logo_description
import io.github.vandmollevej.photopack.resources.photopack_logo
import org.jetbrains.compose.resources.painterResource
import org.jetbrains.compose.resources.stringResource

/** The size of the logo: as wide as a footer button (96 dp), the smallest existing size where the lettering can be read. */
private val LogoSize = 96.dp

/** Peter's PhotoPack logo, unchanged (assets/logo/photopack-logo.png, here as a 512 px copy). */
@Composable
fun PhotoPackLogo(modifier: Modifier = Modifier) {
    Image(
        painter = painterResource(Res.drawable.photopack_logo),
        contentDescription = stringResource(Res.string.logo_description),
        modifier = modifier.size(LogoSize),
    )
}
