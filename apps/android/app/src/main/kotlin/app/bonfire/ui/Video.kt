package app.bonfire.ui

import androidx.annotation.OptIn
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.rounded.Close
import androidx.compose.material3.Button
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.viewinterop.AndroidView
import androidx.compose.ui.window.Dialog
import androidx.compose.ui.window.DialogProperties
import androidx.media3.common.MediaItem
import androidx.media3.common.PlaybackException
import androidx.media3.common.Player
import androidx.media3.common.util.UnstableApi
import androidx.media3.datasource.okhttp.OkHttpDataSource
import androidx.media3.exoplayer.DefaultRenderersFactory
import androidx.media3.exoplayer.ExoPlayer
import androidx.media3.exoplayer.mediacodec.MediaCodecSelector
import androidx.media3.exoplayer.source.DefaultMediaSourceFactory
import androidx.media3.ui.PlayerView
import app.bonfire.data.BlobSource
import app.bonfire.ui.theme.Space
import bonfire.v1.Attachment

/**
 * A video from the hub, played in the app as it comes in: the hub serves
 * ranges, so it starts before it is all here and seeks without the rest
 * (docs/features.md §4.4). A hardware decoder that fails gets one more go
 * with the software ones first; a format the player does not take falls
 * back to another app.
 */
@OptIn(UnstableApi::class)
@Composable
fun VideoPlayer(src: BlobSource, a: Attachment, onOtherApp: () -> Unit, onClose: () -> Unit) {
    val context = LocalContext.current
    var failed by remember { mutableStateOf<String?>(null) }
    // Where a failed decoder left off, once the software ones take over.
    var software by remember { mutableStateOf<Long?>(null) }
    val player = remember(a.blob_id, software) {
        val req = src.link.httpRequest("/v1/blobs/${a.blob_id}", mapOf("session" to src.session)).build()
        val data = OkHttpDataSource.Factory(src.link.http)
            .setDefaultRequestProperties(mapOf("Authorization" to req.header("Authorization").orEmpty()))
        val codecs = if (software == null) MediaCodecSelector.DEFAULT else MediaCodecSelector { mime, secure, tunneling ->
            MediaCodecSelector.DEFAULT.getDecoderInfos(mime, secure, tunneling).sortedBy { it.hardwareAccelerated }
        }
        val renderers = DefaultRenderersFactory(context).setMediaCodecSelector(codecs).setEnableDecoderFallback(true)
        val p = ExoPlayer.Builder(context, renderers).setMediaSourceFactory(DefaultMediaSourceFactory(data)).build()
        p.setMediaItem(MediaItem.Builder().setUri(req.url.toString()).setMimeType(a.mime).build(), software ?: 0L)
        p.addListener(object : Player.Listener {
            override fun onPlayerError(error: PlaybackException) {
                failed = when {
                    error.errorCode == PlaybackException.ERROR_CODE_IO_BAD_HTTP_STATUS -> "取不到这段视频"
                    error.errorCode in DECODER_ERRORS && software == null -> { software = p.currentPosition; null }
                    else -> "放不了这段视频"
                }
            }
        })
        p.prepare()
        p.playWhenReady = true
        p
    }
    DisposableEffect(player) { onDispose { player.release() } }
    Dialog(onClose, DialogProperties(usePlatformDefaultWidth = false, decorFitsSystemWindows = false)) {
        Box(Modifier.fillMaxSize().background(Color.Black)) {
            AndroidView(
                factory = { PlayerView(it).apply { setShowBuffering(PlayerView.SHOW_BUFFERING_WHEN_PLAYING) } },
                update = { it.player = player },
                modifier = Modifier.fillMaxSize(),
            )
            failed?.let { msg ->
                // Over the player's own controls, which can do nothing now.
                Column(
                    Modifier.fillMaxSize().background(Color.Black),
                    horizontalAlignment = Alignment.CenterHorizontally,
                    verticalArrangement = Arrangement.spacedBy(Space.l, Alignment.CenterVertically),
                ) {
                    Text(msg, color = Color.White, style = MaterialTheme.typography.bodyLarge)
                    Button(onClick = { onClose(); onOtherApp() }) { Text("用其他应用打开") }
                }
            }
            IconButton(onClick = onClose, modifier = Modifier.statusBarsPadding().padding(Space.s)) {
                Icon(Icons.Rounded.Close, "关闭", tint = Color.White)
            }
        }
    }
}

private val DECODER_ERRORS = PlaybackException.ERROR_CODE_DECODER_INIT_FAILED..PlaybackException.ERROR_CODE_DECODING_FORMAT_UNSUPPORTED
