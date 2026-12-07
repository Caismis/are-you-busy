package com.attentiongateway.core.classify

import com.attentiongateway.core.model.AppCategory

/**
 * 内置包名 → 分类映射表。
 *
 * 原则：
 * 1. 只写「确定」的包名，拿不准的宁可不写，让它落到 OTHER，由 server 融合其它信号判断；
 * 2. EXACT 优先于 PREFIX，PREFIX 优先于 CONTAINS；
 * 3. 表里出现的主要是国内常用应用 + 少数国际应用，覆盖用户日常场景即可，
 *    不追求应用商店全量（Reuse First：真有缺口后面用「用户覆盖」补，而不是堆包名）。
 *
 * 维护说明：新增应用只改这个文件；分类逻辑在 [AppClassifier]，两边都别写死判断。
 */
object DefaultRules {

    val rules: List<CategoryRule> = buildList {
        // ---------- 工作类 ----------
        addAll(
            listOf(
                // 办公套件
                exact("com.microsoft.office.word", AppCategory.WORK, "Word"),
                exact("com.microsoft.office.excel", AppCategory.WORK, "Excel"),
                exact("com.microsoft.office.powerpoint", AppCategory.WORK, "PowerPoint"),
                exact("com.microsoft.office.officehubrow", AppCategory.WORK, "Microsoft 365"),
                exact("com.wps.office", AppCategory.WORK, "WPS Office"),
                exact("cn.wps.moffice_eng", AppCategory.WORK, "WPS Office 国际版"),
                exact("com.google.android.apps.docs", AppCategory.WORK, "Google Drive"),
                exact("com.google.android.apps.docs.editors.docs", AppCategory.WORK, "Google Docs"),
                exact("com.google.android.apps.docs.editors.sheets", AppCategory.WORK, "Google Sheets"),
                exact("com.google.android.apps.docs.editors.slides", AppCategory.WORK, "Google Slides"),
                // 笔记 / 知识库
                exact("com.notion.id", AppCategory.WORK, "Notion"),
                exact("com.evernote", AppCategory.WORK, "Evernote"),
                exact("com.yinxiang", AppCategory.WORK, "印象笔记"),
                exact("com.google.android.keep", AppCategory.WORK, "Google Keep"),
                exact("md.obsidian", AppCategory.WORK, "Obsidian"),
                // 任务 / 日历
                exact("com.todoist", AppCategory.WORK, "Todoist"),
                exact("com.android.calendar", AppCategory.WORK, "日历"),
                exact("com.google.android.calendar", AppCategory.WORK, "Google 日历"),
                // 开发 / 终端
                exact("com.github.android", AppCategory.WORK, "GitHub"),
                exact("com.termux", AppCategory.WORK, "Termux"),
                exact("com.microsoft.rdc.android", AppCategory.WORK, "远程桌面"),
            ),
        )

        // ---------- 通信类 ----------
        addAll(
            listOf(
                exact("com.tencent.mm", AppCategory.COMMUNICATION, "微信"),
                exact("com.tencent.mobileqq", AppCategory.COMMUNICATION, "QQ"),
                exact("com.tencent.tim", AppCategory.COMMUNICATION, "TIM"),
                exact("com.alibaba.android.rimet", AppCategory.COMMUNICATION, "钉钉"),
                exact("com.tencent.wework", AppCategory.COMMUNICATION, "企业微信"),
                exact("com.ss.android.lark", AppCategory.COMMUNICATION, "飞书"),
                exact("org.telegram.messenger", AppCategory.COMMUNICATION, "Telegram"),
                exact("com.whatsapp", AppCategory.COMMUNICATION, "WhatsApp"),
                exact("com.facebook.orca", AppCategory.COMMUNICATION, "Messenger"),
                exact("com.discord", AppCategory.COMMUNICATION, "Discord"),
                exact("com.slack", AppCategory.COMMUNICATION, "Slack"),
                exact("us.zoom.videomeetings", AppCategory.COMMUNICATION, "Zoom"),
                exact("com.tencent.meeting", AppCategory.COMMUNICATION, "腾讯会议"),
                exact("com.microsoft.teams", AppCategory.COMMUNICATION, "Teams"),
                // 邮件
                exact("com.google.android.gm", AppCategory.COMMUNICATION, "Gmail"),
                exact("com.microsoft.office.outlook", AppCategory.COMMUNICATION, "Outlook"),
                exact("com.android.email", AppCategory.COMMUNICATION, "邮件"),
                // 短信
                exact("com.google.android.apps.messaging", AppCategory.COMMUNICATION, "Messages"),
                exact("com.android.mms", AppCategory.COMMUNICATION, "短信"),
                exact("com.samsung.android.messaging", AppCategory.COMMUNICATION, "三星信息"),
            ),
        )

        // ---------- 娱乐类 ----------
        addAll(
            listOf(
                // 短视频 / 社交信息流
                exact("com.ss.android.ugc.aweme", AppCategory.ENTERTAINMENT, "抖音"),
                exact("com.ss.android.ugc.aweme.lite", AppCategory.ENTERTAINMENT, "抖音极速版"),
                exact("com.smile.gifmaker", AppCategory.ENTERTAINMENT, "快手"),
                exact("com.kuaishou.nebula", AppCategory.ENTERTAINMENT, "快手极速版"),
                exact("com.zhiliaoapp.musically", AppCategory.ENTERTAINMENT, "TikTok"),
                exact("com.xingin.xhs", AppCategory.ENTERTAINMENT, "小红书"),
                exact("com.sina.weibo", AppCategory.ENTERTAINMENT, "微博"),
                exact("com.baidu.tieba", AppCategory.ENTERTAINMENT, "贴吧"),
                exact("com.douban.frodo", AppCategory.ENTERTAINMENT, "豆瓣"),
                exact("com.zhihu.android", AppCategory.ENTERTAINMENT, "知乎"),
                exact("com.instagram.android", AppCategory.ENTERTAINMENT, "Instagram"),
                exact("com.twitter.android", AppCategory.ENTERTAINMENT, "X"),
                // 长视频 / 音频
                exact("tv.danmaku.bili", AppCategory.ENTERTAINMENT, "哔哩哔哩"),
                exact("com.tencent.qqlive", AppCategory.ENTERTAINMENT, "腾讯视频"),
                exact("com.qiyi.video", AppCategory.ENTERTAINMENT, "爱奇艺"),
                exact("com.youku.phone", AppCategory.ENTERTAINMENT, "优酷"),
                exact("com.netflix.mediaclient", AppCategory.ENTERTAINMENT, "Netflix"),
                exact("com.google.android.youtube", AppCategory.ENTERTAINMENT, "YouTube"),
                exact("com.google.android.apps.youtube.music", AppCategory.ENTERTAINMENT, "YouTube Music"),
                exact("com.spotify.music", AppCategory.ENTERTAINMENT, "Spotify"),
                exact("com.netease.cloudmusic", AppCategory.ENTERTAINMENT, "网易云音乐"),
                exact("com.tencent.qqmusic", AppCategory.ENTERTAINMENT, "QQ音乐"),
                // 游戏
                exact("com.tencent.tmgp.sgame", AppCategory.ENTERTAINMENT, "王者荣耀"),
                exact("com.tencent.tmgp.pubgmhd", AppCategory.ENTERTAINMENT, "和平精英"),
                exact("com.miHoYo.Yuanshen", AppCategory.ENTERTAINMENT, "原神"),
                exact("com.tencent.ig", AppCategory.ENTERTAINMENT, "PUBG Mobile"),
                exact("com.supercell.clashofclans", AppCategory.ENTERTAINMENT, "部落冲突"),
                exact("com.roblox.client", AppCategory.ENTERTAINMENT, "Roblox"),
            ),
        )

        // ---------- 其他（明确列出，避免被 CONTAINS 兜底误判）----------
        addAll(
            listOf(
                exact("com.android.chrome", AppCategory.OTHER, "Chrome"),
                exact("com.microsoft.emmx", AppCategory.OTHER, "Edge"),
                exact("com.tencent.mtt", AppCategory.OTHER, "QQ浏览器"),
                exact("com.UCMobile", AppCategory.OTHER, "UC浏览器"),
                exact("com.android.settings", AppCategory.OTHER, "系统设置"),
                exact("com.android.vending", AppCategory.OTHER, "Play 商店"),
                exact("com.android.launcher3", AppCategory.OTHER, "桌面"),
                exact("com.miui.home", AppCategory.OTHER, "MIUI 桌面"),
                exact("com.google.android.apps.nexuslauncher", AppCategory.OTHER, "Pixel 桌面"),
                exact("com.sec.android.app.launcher", AppCategory.OTHER, "三星桌面"),
                exact("com.taobao.taobao", AppCategory.OTHER, "淘宝"),
                exact("com.jingdong.app.mall", AppCategory.OTHER, "京东"),
                exact("com.xunmeng.pinduoduo", AppCategory.OTHER, "拼多多"),
                exact("com.eg.android.AlipayGphone", AppCategory.OTHER, "支付宝"),
                exact("com.android.camera", AppCategory.OTHER, "相机"),
                exact("com.android.gallery3d", AppCategory.OTHER, "相册"),
            ),
        )

        // ---------- 前缀规则 ----------
        addAll(
            listOf(
                prefix("com.tencent.tmgp.", AppCategory.ENTERTAINMENT, "腾讯手游"),
                prefix("com.netease.g", AppCategory.ENTERTAINMENT, "网易游戏"),
                prefix("com.miHoYo.", AppCategory.ENTERTAINMENT, "米哈游游戏"),
                prefix("com.ea.game", AppCategory.ENTERTAINMENT, "EA 游戏"),
                prefix("com.google.android.apps.docs.", AppCategory.WORK, "Google 文档套件"),
            ),
        )

        // ---------- 兜底启发式：只在前面的精确规则都没命中时才用 ----------
        addAll(
            listOf(
                contains("game", AppCategory.ENTERTAINMENT, "包名含 game"),
                contains("video", AppCategory.ENTERTAINMENT, "包名含 video"),
                contains("music", AppCategory.ENTERTAINMENT, "包名含 music"),
                contains("player", AppCategory.ENTERTAINMENT, "包名含 player"),
                contains("messenger", AppCategory.COMMUNICATION, "包名含 messenger"),
                contains("whatsapp", AppCategory.COMMUNICATION, "包名含 whatsapp"),
                contains("telegram", AppCategory.COMMUNICATION, "包名含 telegram"),
                contains("mail", AppCategory.COMMUNICATION, "包名含 mail"),
                contains("office", AppCategory.WORK, "包名含 office"),
                contains("calendar", AppCategory.WORK, "包名含 calendar"),
                contains("terminal", AppCategory.WORK, "包名含 terminal"),
                contains("editor", AppCategory.WORK, "包名含 editor"),
            ),
        )
    }

    private fun exact(pkg: String, category: AppCategory, note: String) =
        CategoryRule(MatchKind.EXACT, pkg, category, note)

    private fun prefix(pkgPrefix: String, category: AppCategory, note: String) =
        CategoryRule(MatchKind.PREFIX, pkgPrefix, category, note)

    private fun contains(fragment: String, category: AppCategory, note: String) =
        CategoryRule(MatchKind.CONTAINS, fragment, category, note)
}
