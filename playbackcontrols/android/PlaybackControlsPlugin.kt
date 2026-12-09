package dev.mygo

import android.content.Context
import android.media.AudioManager
import android.provider.Settings
import android.graphics.Bitmap
import android.util.Base64
import android.view.TextureView
import android.view.View
import android.view.ViewGroup
import java.io.ByteArrayOutputStream
import kotlin.math.roundToInt
import org.json.JSONObject

class PlaybackControlsPlugin : MyGoPlugin {
    private var brightnessRevision = 0L
    private var volumeRevision = 0L

    override fun call(method: String, args: JSONObject, reply: PluginReply) {
        val activity = PluginHost.activity
        if (activity == null) {
            reply.failure(PluginFailure("NoActivity"))
            return
        }
        val window = activity.window
        val audio = activity.getSystemService(Context.AUDIO_SERVICE) as AudioManager
        val stream = AudioManager.STREAM_MUSIC
        val revision = args.optLong("revision")
        when (method) {
            "resumeFrame" -> {
                captureResumeFrame(window.decorView, args, reply)
                return
            }
            "levels" -> {
                val windowLevel = window.attributes.screenBrightness
                val brightness = if (windowLevel >= 0f) windowLevel else
                    Settings.System.getInt(activity.contentResolver, Settings.System.SCREEN_BRIGHTNESS, 128) / 255f
                val maxVolume = audio.getStreamMaxVolume(stream)
                val volume = audio.getStreamVolume(stream).toDouble() / maxVolume.coerceAtLeast(1)
                reply.success(JSONObject().put("brightness", brightness.toDouble().coerceIn(0.0, 1.0))
                    .put("volume", volume).put("deviceVolume", maxVolume > 0 && !audio.isVolumeFixed))
                return
            }
            "brightness", "restoreBrightness" -> if (revision > brightnessRevision) {
                brightnessRevision = revision
                val attrs = window.attributes
                attrs.screenBrightness = if (method == "restoreBrightness") -1f else
                    args.optDouble("value").coerceIn(0.03, 1.0).toFloat()
                window.attributes = attrs
            }
            "volume" -> if (revision > volumeRevision) {
                volumeRevision = revision
                val maximum = audio.getStreamMaxVolume(stream)
                val level = (args.optDouble("value").coerceIn(0.0, 1.0) * maximum).roundToInt()
                if (level != audio.getStreamVolume(stream)) {
                    audio.setStreamVolume(stream, level, 0)
                }
            }
            else -> {
                reply.failure(PluginFailure("NoMethod", method))
                return
            }
        }
        reply.success(null)
    }

    private fun captureResumeFrame(root: View, args: JSONObject, reply: PluginReply) {
        fun textures(view: View): List<TextureView> = when {
            !view.isShown -> emptyList()
            view is TextureView && view.isAvailable -> listOf(view)
            view is ViewGroup -> (0 until view.childCount).flatMap { textures(view.getChildAt(it)) }
            else -> emptyList()
        }
        val width = args.optInt("width")
        val height = args.optInt("height")
        if (width <= 0 || height <= 0) {
            reply.success(null)
            return
        }
        val scale = minOf(1.0, 450.0 / maxOf(width, height))
        val bitmap = runCatching {
            textures(root).singleOrNull()?.getBitmap(
                (width * scale).roundToInt().coerceAtLeast(1),
                (height * scale).roundToInt().coerceAtLeast(1)
            )
        }.getOrNull()
        if (bitmap == null) {
            reply.success(null)
            return
        }
        Thread {
            val jpeg = runCatching {
                ByteArrayOutputStream().use { bytes ->
                    if (bitmap.compress(Bitmap.CompressFormat.JPEG, 75, bytes)) {
                        Base64.encodeToString(bytes.toByteArray(), Base64.NO_WRAP)
                    } else null
                }
            }.getOrNull()
            bitmap.recycle()
            reply.success(jpeg)
        }.start()
    }
}
