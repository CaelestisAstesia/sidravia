package io.github.astesia.sidravia

import android.os.Handler
import android.os.Looper
import android.util.Log
import io.flutter.plugin.common.BinaryMessenger
import io.flutter.plugin.common.MethodCall
import io.flutter.plugin.common.MethodChannel
import java.util.concurrent.Executors

// Calls belong to this Flutter engine. The foreground Service owns the Core
// and can outlive this channel and all of its client conversations.
internal class CoreFrameChannel(messenger: BinaryMessenger) {
    private class Connection(val core: CoreService, val id: Long) {
        var sending = false
        var receiving = false
    }

    private val channel = MethodChannel(messenger, "sidravia/android_frames")
    private val main = Handler(Looper.getMainLooper())
    private val worker = Executors.newCachedThreadPool()
    private val connections = mutableMapOf<Long, Connection>()
    private var closed = false

    init {
        channel.setMethodCallHandler(::handle)
    }

    private fun handle(call: MethodCall, result: MethodChannel.Result) {
        if (call.method == "open") {
            val generation = call.argument<String>("generation")
            val core = CoreService.activeCore()
            val id = if (core != null && generation != null) core.openFrames(generation) else 0L
            if (core == null || id <= 0) {
                result.error("ipc_connection_failed", null, null)
                return
            }
            connections[id] = Connection(core, id)
            Log.d("SidraviaCore", "Opened an in-process IPC connection")
            result.success(id)
            return
        }

        val id = call.argument<Number>("id")?.toLong()
        val connection = id?.let(connections::get)
        when (call.method) {
            "close" -> {
                if (connection != null) {
                    connections.remove(connection.id)
                    connection.core.closeFrames(connection.id)
                }
                result.success(null)
            }
            "read" -> receive(connection, result)
            "send" -> send(connection, call.argument<ByteArray>("bytes"), result)
            else -> result.notImplemented()
        }
    }

    private fun receive(connection: Connection?, result: MethodChannel.Result) {
        if (connection == null || connection.receiving) {
            result.error("ipc_disconnected", null, null)
            return
        }
        connection.receiving = true
        worker.execute {
            val frame = connection.core.receiveFrame(connection.id)
            main.post {
                connection.receiving = false
                if (!closed) result.success(frame)
            }
        }
    }

    private fun send(connection: Connection?, bytes: ByteArray?, result: MethodChannel.Result) {
        if (connection == null || bytes == null || connection.sending) {
            result.error("ipc_disconnected", null, null)
            return
        }
        connection.sending = true
        worker.execute {
            val sent = connection.core.sendFrame(connection.id, bytes)
            main.post {
                connection.sending = false
                if (!closed) {
                    if (sent) result.success(null)
                    else result.error("ipc_disconnected", null, null)
                }
            }
        }
    }

    fun close() {
        closed = true
        channel.setMethodCallHandler(null)
        for (connection in connections.values) {
            connection.core.closeFrames(connection.id)
        }
        connections.clear()
        worker.shutdown()
    }
}
