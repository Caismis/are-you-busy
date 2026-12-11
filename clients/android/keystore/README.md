# 公开的自用 debug 签名

`selfuse-debug.keystore` 是**故意公开**的 debug 签名，alias `androiddebugkey`，store/key password 都是 `android`。
证书 SHA-256 digest：`18800cbe6ed1ea5e701ea8ff38bb23dfbba8078a0e3837369c4a119a5aaf28ae`。

用途只有一个：让任何机器构建出的 Android 自用 debug APK 都用同一证书，从而可以互相覆盖安装并保留本机数据。
它不是发布签名，不能证明 APK 来源可信；任何人都可以用它签名别的 APK。真正上架或对外正式发布必须使用单独保管的私有 release key / Play App Signing。
