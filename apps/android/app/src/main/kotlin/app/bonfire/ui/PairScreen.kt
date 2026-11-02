package app.bonfire.ui

import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.safeDrawingPadding
import androidx.compose.foundation.layout.widthIn
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.QrCodeScanner
import androidx.compose.material3.Button
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.unit.dp
import app.bonfire.data.Hubs
import app.bonfire.net.KindleLink
import app.bonfire.net.LocalNetwork
import app.bonfire.net.Pairing
import com.google.mlkit.vision.barcode.common.Barcode
import com.google.mlkit.vision.codescanner.GmsBarcodeScannerOptions
import com.google.mlkit.vision.codescanner.GmsBarcodeScanning
import kotlinx.coroutines.launch

/**
 * Kindle: pair this phone with a hub by scanning the QR code that
 * `firelink kindle device` prints, or by pasting its link
 * (docs/architecture.md §13.3).
 */
@Composable
fun PairScreen(hubs: Hubs, incoming: KindleLink?, onDone: () -> Unit, onCancel: (() -> Unit)?) {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    var text by remember { mutableStateOf("") }
    var link by remember { mutableStateOf(incoming) }
    var busy by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf<String?>(null) }

    LaunchedEffect(incoming) { if (incoming != null) link = incoming }

    fun redeem(k: KindleLink) {
        busy = true
        error = null
        scope.launch {
            try {
                hubs.pair(k)
                onDone()
            } catch (e: Exception) {
                error = if (LocalNetwork.missing(context, k.hubUrl, k.pin)) "要允许 Bonfire 访问本地网络，才能连上内网里的 hub"
                else e.message ?: "配对失败"
            } finally {
                busy = false
            }
        }
    }

    // A hub in the local network: ask first (Android 17), then pair either way.
    var asking by remember { mutableStateOf<KindleLink?>(null) }
    val askLocal = rememberLauncherForActivityResult(ActivityResultContracts.RequestPermission()) {
        asking?.let(::redeem)
        asking = null
    }

    fun pair(k: KindleLink) {
        if (LocalNetwork.missing(context, k.hubUrl, k.pin)) {
            asking = k
            askLocal.launch(LocalNetwork.PERMISSION)
        } else {
            redeem(k)
        }
    }

    Column(
        Modifier.fillMaxSize().safeDrawingPadding().padding(24.dp),
        horizontalAlignment = Alignment.CenterHorizontally,
        verticalArrangement = Arrangement.Center,
    ) {
        Column(Modifier.widthIn(max = 480.dp), verticalArrangement = Arrangement.spacedBy(16.dp)) {
            Text("点燃篝火", style = MaterialTheme.typography.headlineMedium)
            Text(
                "在 hub 上运行 firelink kindle device <名字>，扫描它显示的二维码，或者粘贴它给出的 bonfire://kindle 链接。",
                style = MaterialTheme.typography.bodyMedium,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
            )
            val k = link
            if (k != null) {
                Text("要配对的 hub：", style = MaterialTheme.typography.labelLarge)
                Text(k.hubUrl, style = MaterialTheme.typography.bodyLarge)
                Row(horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                    Capsule("配对", { pair(k) }, emphasized = true, enabled = !busy, busy = busy)
                    Capsule("换一个", { link = null }, enabled = !busy)
                }
            } else {
                Button(
                    onClick = {
                        val opts = GmsBarcodeScannerOptions.Builder().setBarcodeFormats(Barcode.FORMAT_QR_CODE).build()
                        GmsBarcodeScanning.getClient(context, opts).startScan()
                            .addOnSuccessListener { code ->
                                val parsed = Pairing.parse(code.rawValue.orEmpty())
                                if (parsed == null) error = "这不是 Bonfire 的配对二维码" else link = parsed
                            }
                            .addOnFailureListener { error = "扫码失败：${it.message}" }
                    },
                    modifier = Modifier.fillMaxWidth(),
                ) {
                    Icon(Icons.Default.QrCodeScanner, contentDescription = null)
                    Spacer(Modifier.padding(4.dp))
                    Text("扫描二维码")
                }
                WellField(text, { text = it }, "或者粘贴链接")
                Capsule("下一步", {
                    val parsed = Pairing.parse(text)
                    if (parsed == null) error = "链接格式不对，应该是 bonfire://kindle?hub=…&code=…" else link = parsed
                }, enabled = text.isNotBlank())
            }
            if (busy) CircularProgressIndicator()
            error?.let { Text(it, color = MaterialTheme.colorScheme.error) }
            if (onCancel != null) {
                Spacer(Modifier.height(8.dp))
                Capsule("取消", onCancel)
            }
        }
    }
}
