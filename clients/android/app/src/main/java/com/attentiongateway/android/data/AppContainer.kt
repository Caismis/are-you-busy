package com.attentiongateway.android.data

import android.content.Context
import com.attentiongateway.android.collect.SignalCollector
import com.attentiongateway.android.net.AgwApiClient
import com.attentiongateway.android.net.ConnectionTester
import com.attentiongateway.android.service.NotificationDispatcher
import com.attentiongateway.core.classify.AppClassifier

/**
 * 进程内单例依赖。
 *
 * 为什么不用 DI 框架：依赖只有 6 个、生命周期等于进程，引 Hilt/Koin 的编译期成本和
 * 学习成本都换不来任何东西。手工装配看得见、测起来也好替换。
 *
 * 注意：**不要在 Application 之外自己 new 这些类**——队列和已投递缓存必须是同一份实例，
 * 否则会出现「服务写队列、界面读到另一份」的诡异问题。
 */
class AppContainer(context: Context) {

    private val appContext = context.applicationContext

    val settings = Settings(appContext)
    val outbox = OutboxStore(appContext)
    val delivered = DeliveredStore(appContext)
    val api = AgwApiClient(settings)

    /**
     * 「测试连接」用。与 [api] 分开是刻意的：它的超时更短（用户点按钮，等不了 15 秒），
     * 而且它接受**未保存的**地址和 token，方便用户在对话框里先试再存。
     */
    val connectionTester = ConnectionTester()
    val dispatcher = NotificationDispatcher(appContext) { settings.notificationIntentSecret }

    /**
     * 分类器。目前只挂内置规则表。
     * 扩展点：将来做「用户手动指定某个应用属于工作/娱乐」时，把覆盖表从设置里读出来传进这里，
     * 分类逻辑本身不用改（AppClassifier 已经支持 overrides）。
     */
    val classifier = AppClassifier()

    val collector = SignalCollector(appContext, settings, classifier)
}