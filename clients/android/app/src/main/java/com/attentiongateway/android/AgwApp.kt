package com.attentiongateway.android

import android.app.Application
import com.attentiongateway.android.data.AppContainer
import com.attentiongateway.android.keepalive.KeepAliveWorker
import com.attentiongateway.android.service.NotificationDispatcher

/**
 * 应用入口。
 *
 * 只做三件事：建容器（单例依赖）、建通知通道、排看门狗任务。
 * 采集循环不在这里启动——前台服务才是唯一入口，冷启动也走 SignalService.start。
 */
class AgwApp : Application() {

    lateinit var container: AppContainer
        private set

    override fun onCreate() {
        super.onCreate()
        container = AppContainer(this)
        NotificationDispatcher.ensureChannels(this)
        KeepAliveWorker.schedule(this)
    }
}

/** 便捷取容器的扩展，避免到处写 (application as AgwApp).container。 */
val android.content.Context.agwContainer: AppContainer
    get() = (applicationContext as AgwApp).container