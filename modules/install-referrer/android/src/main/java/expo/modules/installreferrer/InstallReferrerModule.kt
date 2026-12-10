package expo.modules.installreferrer

import com.android.installreferrer.api.InstallReferrerClient
import com.android.installreferrer.api.InstallReferrerStateListener
import expo.modules.kotlin.Promise
import expo.modules.kotlin.modules.Module
import expo.modules.kotlin.modules.ModuleDefinition
import java.util.concurrent.atomic.AtomicBoolean

/**
 * Reads the Play install referrer string. Resolves null whenever it is not
 * available (no Play Store, service error, sideloaded build) and never rejects:
 * the JS caller treats a missing referrer and a failure the same way.
 */
class InstallReferrerModule : Module() {
  override fun definition() = ModuleDefinition {
    Name("InstallReferrer")

    AsyncFunction("getInstallReferrer") { promise: Promise ->
      val context = appContext.reactContext?.applicationContext
      if (context == null) {
        promise.resolve(null)
        return@AsyncFunction
      }

      val settled = AtomicBoolean(false)
      val client: InstallReferrerClient
      try {
        client = InstallReferrerClient.newBuilder(context).build()
      } catch (_: Throwable) {
        promise.resolve(null)
        return@AsyncFunction
      }

      fun finish(referrer: String?) {
        if (!settled.compareAndSet(false, true)) return
        promise.resolve(referrer)
        try {
          client.endConnection()
        } catch (_: Throwable) {
          // Already disconnected.
        }
      }

      try {
        client.startConnection(object : InstallReferrerStateListener {
          override fun onInstallReferrerSetupFinished(responseCode: Int) {
            if (responseCode != InstallReferrerClient.InstallReferrerResponse.OK) {
              finish(null)
              return
            }
            val referrer = try {
              client.installReferrer.installReferrer
            } catch (_: Throwable) {
              null
            }
            finish(referrer)
          }

          override fun onInstallReferrerServiceDisconnected() {
            finish(null)
          }
        })
      } catch (_: Throwable) {
        finish(null)
      }
    }
  }
}
