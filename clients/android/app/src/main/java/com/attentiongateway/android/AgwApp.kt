package com.attentiongateway.android

import android.app.Application
import com.attentiongateway.android.data.AppContainer
import com.attentiongateway.android.keepalive.KeepAliveJobService
import com.attentiongateway.android.service.NotificationDispatcher
import com.attentiongateway.android.ui.LanguageManager

/**
 * 应用入口。
 *
 * 只做四件事：同步语言偏好、建容器（单例依赖）、建通知通道、排看门狗任务。
 * 采集循环不在这里启动——前台服务才是唯一入口，冷启动也走 SignalService.start。
 *
 * 语言必须在这里同步：Activity 创建时资源已经按 locale 解析过了，
 * 晚一步就会先闪一下系统语言再跳变。
 */
class AgwApp : Application() {

    lateinit var container: AppContainer
        private set

    override fun onCreate() {
        super.onCreate()
        container = AppContainer(this)
        // 必须在任何 Activity / 通知构造之前
        LanguageManager.applySaved(this)
        NotificationDispatcher.ensureChannels(this)
        KeepAliveJobService.schedule(this)
    }
}

/** 便捷取容器的扩展，避免到处写 (application as AgwApp).container。 */
val android.content.Context.agwContainer: AppContainer
    get() = (applicationContext as AgwApp).container