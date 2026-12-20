# Security policy · 安全报告

## Report a vulnerability privately

If Carben exposes session content, copies unexpected files, or creates an unsafe resume command, **keep the details out of issues, pull requests and discussions**. The same applies to any suspected security problem.

1. Open [Security advisories](https://github.com/stabey/carben/security/advisories) and choose **Report a vulnerability** if available.
2. If the button is missing, use the [contact request](https://github.com/stabey/carben/issues/new?template=03-contact.yml) to ask for a private channel. **This request is an ordinary issue.** Keep the default title, check the box and add nothing else. Wait for a maintainer to confirm a private channel before sending any details.
3. In the private report, include the Carben version or commit, OS, affected feature, expected and observed behavior, impact and the smallest reproduction you can create with invented data.

Even in private, never send real agent transcripts, credentials, SSH configuration, a database, a mirror or a copy of your `data/` folder. Use synthetic sessions and check screenshots and logs for paths, hostnames, IDs and command output. Please coordinate disclosure with the maintainers.

## 私下报告安全问题

如果发现会话内容泄露、意外复制文件、恢复命令不安全等问题，**请勿在 Issue、拉取请求或讨论区披露详情**。

1. 打开 [Security advisories](https://github.com/stabey/carben/security/advisories)。如果有 **Report a vulnerability** 按钮，请通过它私下报告。
2. 如果没有该按钮，可用[联系请求](https://github.com/stabey/carben/issues/new?template=03-contact.yml)询问私下沟通方式。**这是一条普通 Issue。** 请保留默认标题，只勾选确认框，不添加其他内容。等维护者确认私下沟通渠道后再发送详情。
3. 私下报告请注明 Carben 版本或提交、操作系统、受影响的功能、预期与实际行为、影响范围，以及用虚构数据复现问题的最少步骤。

即使私下沟通，也请勿发送真实会话、凭据、SSH 配置、数据库、镜像或 `data/` 目录。请使用合成会话，检查截图和日志中的路径、主机名、ID 和命令输出，并与维护者协商披露时间。
