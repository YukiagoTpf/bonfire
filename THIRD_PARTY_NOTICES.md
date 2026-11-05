# 第三方代码

仓库里直接包含的第三方文件。通过包管理器引入的依赖不在这里列，见 `go.mod`、`apps/android/gradle/libs.versions.toml` 和 `apps/apple/project.yml`。

| 文件 | 来源 | 许可证 |
| --- | --- | --- |
| `apps/android/gradlew`、`apps/android/gradlew.bat`、`apps/android/gradle/wrapper/gradle-wrapper.jar` | [Gradle](https://github.com/gradle/gradle) 9.8.2 生成的 wrapper | Apache-2.0 |

通过包管理器引入、版本钉死、要单独说明的依赖：

| 依赖 | 用在 | 许可证 |
| --- | --- | --- |
| [ZXing](https://github.com/zxing/zxing) `com.google.zxing:core` 3.5.4 | Android App 把配对链接画成二维码（添加设备） | Apache-2.0 |
