/* DWZ ShortURL public front-end i18n runtime (v1.20).
 * Generated into assets/public-i18n.js by ops/build_public_i18n.mjs together with
 * the dictionary from frontend/src/i18n/public-en.json. Do not edit the built
 * assets file by hand.
 *
 * Behaviour: zh-CN is the zero-cost default (no DOM work). When the visitor has
 * stored en-US in localStorage/cookie dwz_locale, text nodes, common attributes,
 * <title>, meta description / Open Graph tags and dynamically inserted DOM are
 * translated via exact dictionary lookups. A floating language switch is
 * injected bottom-right; switching stores the preference and reloads the page.
 */
(function () {
  var DICT = {"1 天":"1 day","1 年":"1 year","1. 在身份验证器 App（Google Authenticator、Microsoft Authenticator 等）中扫描二维码，或手动添加密钥：":"1. Scan the QR code in an authenticator app (Google Authenticator, Microsoft Authenticator, etc.) or add the secret manually:","15 个工作日内":"within 15 business days","16 位查询编号":"16-character ticket number","180 天":"180 days","2. 输入当前登录密码与 App 显示的 6 位动态验证码完成绑定：":"2. Enter your current password and the 6-digit code from the app to finish:","30 天":"30 days","404 页导航":"404 navigation","48 小时内":"within 48 hours","48 小时内人工复核":"Human review within 48 hours","6 位动态验证码（身份验证器 App）":"6-digit code (authenticator app)","6 位数字":"6 digits","6–8 位专属后缀，让短链更好记，也更像你的品牌。":"A 6–8 character suffix that is easier to remember and fits your brand.","6–8 位，仅限小写 a–z 和数字 0–5。":"6–8 characters: lowercase a–z and digits 0–5.","7 天":"7 days","8-64 位，含字母和数字":"8–64 characters, letters and digits","90 天":"90 days","API 密钥按权限范围调用":"Scoped API-key access","API 文档":"API Docs","CSV 批量导入与导出":"CSV bulk import and export","DWZ 短网址":"DWZ ShortURL","FREE · 无需安装":"FREE · No install needed","SSRF 双向防护、违规链接拦截与访问限流，默认开启。":"Bidirectional SSRF protection, abuse interception and rate limiting — enabled by default.","TOTP 密钥（AES-256-GCM 加密）、恢复码哈希（SHA-256）、登录设备 IP / User-Agent / 设备名 / 登录与最近活跃时间":"TOTP secret (AES-256-GCM encrypted), recovery-code hashes (SHA-256), device IP / User-Agent / name / sign-in and last-active times","TOTP 绑定二维码":"TOTP binding QR code","Top 短链":"Top links","UTF-8 编码，最多按后台批量上限处理":"UTF-8 encoded; processed up to the configured batch limit","https://example.com/a,标题A,,7&#10;https://example.com/b,,,0":"https://example.com/a,Example A,,7&#10;https://example.com/b,,,0","url,标题,自定义短码,有效期天数":"url,title,custom,expire_days","· 会员中心":"· Member Center","← 返回首页":"← Back to home","《用户协议》":"Terms of Service","《隐私政策》":"Privacy Policy","【短链举报】+ 被举报短链地址":"[Short link report] + reported short URL","一、我们收集的信息":"1. Information we collect","一、服务说明":"1. Service","一套短链，覆盖常见分享场景":"One short-link platform for everyday sharing scenarios","一次处理多个网址":"Shorten many URLs at once","一次处理最多 100 条链接，适合活动投放与内容迁移。":"Process up to 100 links at a time — great for campaigns and content migration.","一眼记住":"instantly memorable","一行请求，接入你的业务":"One request to integrate with your product","一键复制短链与二维码":"Copy the short link and QR code in one click","一键续期":"Renew all","七、协议变更":"7. Changes to these terms","七、政策更新":"7. Policy updates","三、留存期限":"3. Retention","三、禁止行为":"3. Prohibited conduct","下载 CSV 模板":"Download CSV template","下载二维码":"Download QR code","不区分大小写，可带连字符或空格。按 IP 限流 30 次/10 分钟。":"Case-insensitive; hyphens or spaces are allowed. Rate-limited per IP to 30 lookups / 10 minutes.","不向任何第三方出售或共享":"never sell or share with any third party","不存储、不审查目标网站的内容本体":"do not store or review the content of destination sites","与":"and","两次输入的密码不一致":"Passwords do not match","两步验证与登录设备":"Two-step verification and devices","两步验证已关闭":"Two-step verification disabled","两步验证已开启，请立即保存恢复码":"Two-step verification enabled — save your recovery codes now","两步验证码不正确":"Incorrect two-step code","两步验证配置保留至你关闭或注销；登录设备记录在会话失效后仍保留用于安全审计，最长 180 天由清理任务删除；注销账号时清除两步验证配置":"Two-step verification settings are kept until you disable them or close your account; device records remain for security auditing after sessions expire and are deleted by the cleanup task within 180 days; closing your account clears two-step verification settings","两步验证（TOTP）":"Two-step verification (TOTP)","为不同内容设置独立短码":"Use a separate code for each piece of content","为不同渠道生成专属短码":"Create dedicated codes for each channel","为分享而生的每个细节":"Every detail built for sharing","为敏感链接设置访问口令，访客输入密码后才能跳转。":"Protect sensitive links with a password visitors must enter before redirecting.","主导航":"Main navigation","举报与联系通道":"report and contact channels","举报范围":"Scope","举报通道":"report channel","举报邮箱":"Abuse email","举报（推荐，直接进入审核队列）。我们承诺":"below (recommended — it goes straight to the review queue). We promise to","二、我们如何使用信息":"2. How we use information","二、账号规则":"2. Accounts","二维码":"QR code","二维码本地生成，隐私无忧":"QR codes generated locally for privacy","五、你的权利":"5. Your rights","五、免责声明":"5. Disclaimer","产品":"Product","产品介绍":"Product overview","仅主域名":"Root domain only","仅用于：提供与改进短链服务；执行限流、违规拦截等安全策略；生成你本人可见的点击统计；履行法律法规要求的留存义务。我们":"Only to: provide and improve the short-link service; enforce rate limits and abuse blocking; generate click analytics visible to you; meet legal retention duties. We","仅重试失败行":"Retry failed rows only","从生成到追踪，把短链接真正会用到的能力一次配齐。":"Everything you actually need from link creation to tracking, in one place.","会员中心":"Member center","会员中心导航":"Member console navigation","会话 Cookie（PHPSESSID）、登录令牌 Cookie（dwz_member）":"Session cookie (PHPSESSID) and sign-in token cookie (dwz_member)","你的个人信息，除非法律强制要求。":"your personal information unless required by law.","你的短链接已就绪":"Your short link is ready","你的联系方式":"Your contact","你访问的页面不存在":"The page you are looking for does not exist","使用本服务生成或传播指向以下内容的短链，一经发现立即封禁并保留追责权利：":"Creating or distributing short links to the following is banned immediately upon discovery, with legal action reserved:","例如 K7Q2M4XZ6B3N5V7A":"e.g. K7Q2M4XZ6B3N5V7A","例如 https://你的域名/abc123 或 abc123":"e.g. https://your-domain/abc123 or abc123","例如 link25":"e.g. link25","例如：活动 / 社媒 / 产品":"e.g. Campaign / Social / Product","依据《个人信息保护法》，你有权：查阅、复制你的个人信息；更正、补充；删除；撤回同意；注销账号。行使方式：通过本页底部联系方式提出，我们将在 15 个工作日内响应。":"Under the Personal Information Protection Law you may access, copy, correct, supplement, delete your personal information, withdraw consent and close your account. To exercise these rights, contact us via the details at the bottom of this page; we respond within 15 business days.","侵权内容":"Infringing content","保存":"Save","保存到我的短链":"Save to my links","修改后邮箱验证状态会重置，需重新点击首页验证条发送验证邮件。":"Changing email resets verification; send a new verification email from the banner on the home page.","修改密码":"Change password","修改成功后，所有设备上的登录状态都会失效，需要用新密码重新登录。":"After a successful change all devices are signed out and must sign in with the new password.","修改有效期":"Change expiry","修改邮箱":"Change email","停用账号并停止名下短链":"Disable the account and stop its links","免费、安全、可追踪的短网址服务。短网址由用户生成，目标网站内容与本站无关。":"A free, secure, trackable URL shortening service. Links are created by users; destination content is unrelated to this site.","免费、安全、可追踪的短网址服务。粘贴长链接，立即获得简洁短链，支持自定义短码、访问密码、有效期与本地二维码。":"Free, secure, trackable short links. Paste a long URL to get a clean short link instantly, with custom codes, access passwords, expiry and local QR codes.","免费专业的网址缩短服务，支持自定义短码、有效期、访问密码、二维码与批量生成。":"Free, professional URL shortening with custom codes, expiry, access passwords, QR codes and batch creation.","免费专业的网址缩短服务，支持自定义短码、有效期、访问密码、二维码与批量生成。注册即用，秒级生成，永久有效。":"Free, professional URL shortening with custom codes, expiry, access passwords, QR codes and batch creation. Sign up and shorten links in seconds — free forever.","全部退出":"Sign out all","八、联系":"8. Contact","八、联系我们":"8. Contact us","六、未成年人保护":"6. Minors","六、知识产权":"6. Intellectual property","关于":"About","关闭":"Close","关闭两步验证":"Disable two-step verification","关闭提示":"Close notice","关闭结果弹窗":"Close result dialog","其他举报方式":"Other reporting channels","其他违法":"Other violations","再生成一条":"Create another","分组筛选":"Group filter","分组（可选）":"Group (optional)","创建":"Create","创建成功":"Created","创建短链":"Create link","删除":"Delete","删除短链":"Delete link","刷新":"Refresh","刷新列表":"Refresh list","刷新状态":"Refresh status","剩余一次性恢复码：":"Remaining one-time recovery codes:","功能":"Features","功能特性":"Features","加载两步验证状态失败":"Failed to load two-step verification status","加载中…":"Loading…","加载数据失败":"Failed to load data","加载登录设备失败":"Failed to load signed-in devices","包含字段":"Fields","匿名生成短链":"Anonymous link creation","协议相关事宜请通过":"For terms-related matters, use the","去登录":"Sign in","反馈问题与功能建议":"Report issues and request features","发现":"Found","发现利用本站短链传播违法不良信息的，欢迎通过下方":"If you find short links on this site spreading illegal or harmful content, report them through the","发送失败":"Send failed","发送重置邮件":"Send reset email","发送验证邮件":"Send verification email","取消":"Cancel","取消选择":"Clear selection","各类记录的默认留存期如下（可由站点管理员在后台「系统配置」中调整，最低 1 天、最高 3650 天；调整后以站点公示的当前配置为准）：":"Default retention for each record type is below (administrators may adjust it under System Settings, from 1 to 3650 days; the site's current configuration prevails):","后即可生成短链。":" to create links.","后可使用（输入内容会保留）。":" (your input is preserved).","周期内点击":"Clicks in period","响应你的个人信息权利请求。":"to your personal-information requests.","四、Cookie 说明":"4. Cookies","四、处置规则":"4. Enforcement","团队与运维":"Teams & operations","国家 / 地区":"Country / Region","在上方自助查询（留下可用的邮箱地址时，系统也会按站点 SMTP 配置发送处理结果通知邮件）；⑤ 涉刑涉恐线索移送公安机关。":"above to check it themselves (if a usable email address is left, the system may also send an outcome email per the site SMTP settings); ⑤ criminal or terrorism-related leads are referred to the police.","在线":"Online","在线举报":"Online report","在线表单":"online form","场景":"Use cases","填写下方表单即可直接提交到本站审核队列（无需登录，联系方式选填）。提交后会立即进入后台「违规审核」，核实违规的短链将停止跳转。请勿提交虚假举报。":"Fill in the form below to submit directly to our review queue (no sign-in needed; contact is optional). Reports go straight to the admin review queue, and confirmed abusive links stop redirecting. Do not submit false reports.","处理完毕并归档后保留至不超过 180 天，用于复核与合规留存":"Kept for no more than 180 days after handling and archiving for review and compliance retention","处理流程":"Handling process","复制":"Copy","复制全部":"Copy all","复制失败，请手动复制":"Copy failed — please copy manually","复制失败，请手动选择复制":"Copy failed — select and copy manually","复制密钥":"Copy secret","复制短链":"Copy short link","复制链接开始分享，或生成二维码用于手机扫码。":"Copy it to start sharing, or generate a QR code for mobile scanning.","失败":"Failed","字段":"Field","安全审计":"Security auditing","安全防护":"Security","完成复核：确认违规的链接将立即停止跳转并删除，同时向举报人反馈结果。":"complete a review: confirmed abusive links are disabled and deleted immediately, and the reporter is notified of the outcome.","审计日志":"Audit logs","密码":"Password","密码 8-64 位":"Password must be 8–64 characters","密码已重置，请用新密码登录":"Password reset — sign in with the new password","密码需同时包含字母和数字":"Password must contain both letters and digits","密钥已复制":"Secret copied","对疑似违规链接，本站有权：拦截创建、暂停跳转（返回违规提示页）、删除短链、封禁账号与 IP；对监管或权利人投诉，按":"For suspected abusive links we may block creation, pause redirects (showing a violation notice), delete links and ban accounts and IPs. For regulator or rights-holder complaints we respond within 48 hours following the","导入":"Import","导入短链 (CSV)":"Import links (CSV)","导出 CSV":"Export CSV","导出二维码":"Export QR codes","导出失败":"Export failed","导出点击数据复盘投放效果":"Export click data to review campaign performance","将已过期 / 即将到期（7 天内）的短链统一续期，请选择续期时长。":"Renew expired links and links expiring within 7 days. Choose the renewal length.","小红书、微博、公众号等场景对链接长度和可读性敏感，短链让分享更自然。":"Platforms like Xiaohongshu, Weibo and WeChat Official Accounts are sensitive to link length and readability — short links make sharing natural.","展开导航菜单":"Open navigation menu","已复制到剪贴板":"Copied to clipboard","已复制短链":"Short link copied","已导出 CSV":"CSV exported","已清空本机记录":"Local history cleared","已设置":"Set","已达到访问次数上限":"Visit limit reached","已过期":"Expired","已退出该设备":"Device signed out","已选":"Selected","市场、运营与开发共用一套短链后台，权限、审计与 API 密钥清晰可控。":"Marketing, ops and engineering share one console with clear roles, audit logs and API keys.","建议定期更换密码，修改后所有设备需重新登录":"Change your password regularly; all devices must sign in again afterwards","开启两步验证":"Enable two-step verification","开启后请妥善保存一次性恢复码。若手机丢失，可用恢复码登录并重新绑定。":"Store the one-time recovery codes safely after enabling. If you lose your phone, use a recovery code to sign in and re-bind.","开启失败":"Failed to enable","开始导入":"Start import","开源仓库":"Source repository","当前站点已开启「仅注册使用」：":"This site requires an account: ","当前设备":"This device","必要 Cookie":"essential cookies","总点击":"Total clicks","恢复码仅用于丢失验证器时登录或关闭两步验证；每个恢复码只能使用一次。修改密码、邮箱、注销账号及安全设置时也需通过两步验证。":"Recovery codes are only for signing in or disabling two-step verification when your authenticator is lost; each code works once. Changing password, email, closing the account and security settings also require two-step verification.","恢复码已复制":"Recovery codes copied","恢复码已重新生成，请立即保存":"Recovery codes regenerated — save them now","恶意举报":"Malicious reports","恶意技术内容":"Malicious technical content","您的邮箱尚未验证。":"Your email is not verified yet.","成功":"Success","我们不建议不满 14 周岁的未成年人在无监护人陪同下注册使用。若监护人发现相关信息，可联系我们删除。":"We do not recommend registration by minors under 14 without a guardian. Guardians who find related information may contact us for deletion.","我们通过开源仓库与举报通道保持联系。功能建议、使用问题或违规信息反馈，都可以从这里找到入口。":"Reach us through the open-source repository and the abuse report channel for feature requests, support or reporting violations.","我已安全保存":"I have saved them safely","我已阅读并同意":"I have read and agree to the","我的短链":"My links","我知道了":"Got it","或输入一次性恢复码":"or enter a one-time recovery code","批量创建":"Batch create","批量创建失败":"Batch creation failed","批量创建短链":"Batch create links","批量删除":"Bulk delete","批量刷链、绕过限流、爬虫攻击、将本站用于跳转追踪黑产":"Bulk link spam, bypassing rate limits, crawler attacks, using this site for illicit redirect tracking","批量处理与统一管理入口":"Batch processing and one management console","批量工具":"Batch tool","批量操作":"Bulk actions","批量改分组":"Bulk change group","批量生成":"Batch create","批量生成使用随机短码且永久有效":"Batch links use random codes and never expire","批量生成使用随机短码且永久有效，需登录后使用。":"Batch links use random codes and never expire; sign-in required.","批量生成失败":"Batch creation failed","批量生成完成":"Batch complete","批量生成需要登录：":"Sign in to use batch creation: ","批量续期 30 天":"Renew selected 30 days","把复杂链接放进简介和评论区":"Put complex links in bios and comment sections","把长链接，变成":"Turn long links into","投放素材、海报与短信里的长链接不再折断，配合自定义短码强化品牌记忆。":"Long URLs in creatives, posters and SMS no longer break, while custom codes reinforce brand recall.","拖拽 CSV / TXT 文件到这里，或点击选择文件":"Drag a CSV / TXT file here, or click to choose one","持续保留至你主动注销；注销后立即删除，历史日志中的标识会匿名化":"Kept until you close your account; deleted immediately on closure, and identifiers in historical logs are anonymized","持续保留至你删除或账号注销；注销后停止跳转，统计数据仅以匿名聚合形式保留":"Kept until you delete it or close your account; after closure links stop redirecting and statistics remain only in anonymous aggregate form","按分组筛选":"Filter by group","按有效期自动下线活动链接":"Expire campaign links automatically","按状态筛选":"Filter by status","捏造事实、恶意投诉干扰正常服务的，本站保留追究法律责任的权利。":"We reserve the right to pursue legal action for fabricated or malicious reports that disrupt normal service.","接入参数、示例与错误码":"Parameters, examples and error codes","提交举报":"Submit report","提交举报时系统会给出一个":"When you submit a report the system gives you a","提交即表示同意我们按《隐私政策》处理必要的举报信息。":"By submitting you agree that we may process the necessary report data per the Privacy Policy.","提供 RESTful 接口与 API 密钥认证，支持单条、批量生成与用量统计，适合脚本、自动化和业务系统集成。":"RESTful endpoints with API-key authentication for single and batch creation plus usage analytics — ideal for scripts, automation and business systems.","提供短链服务、防滥用限流、违规内容审计":"Provide the short-link service, abuse rate limiting and content auditing","提示：「访问短链」会打开一次跳转，将计入点击统计。":"Note: “Visit short link” opens one redirect and counts as a click.","搜索":"Search","搜索短码 / 目标地址":"Search code / destination","操作失败":"Operation failed","操作审计与违规链接拦截":"Audit logs and abuse blocking","操作者、操作类型、资源、操作详情、IP 地址、User-Agent、时间":"Actor, action, resource, details, IP address, User-Agent, time","操作行为、IP、UA（审计日志）":"Actions, IP, UA (audit logs)","支持 http:// 和 https://，未填写协议时会自动补全。":"Supports http:// and https://; a missing scheme is added automatically.","支持完整短链地址、/r/短码 或 6-8 位短码。":"Accepts a full short URL, /r/<code>, or a 6–8 character code.","收到举报后：① 48 小时内人工复核；② 确认违规立即停止跳转并删除短链；③ 视情节封禁创建者账号与 IP；④ 在后台回填处理结果，举报人可凭":"After receiving a report: ① human review within 48 hours; ② confirmed links stop redirecting and are deleted immediately; ③ creator accounts and IPs may be banned; ④ the outcome is recorded in the admin console, and the reporter can use the","数据":"Data","数据中心":"Analytics","数据统计":"Analytics","新密码（8-64 位，含字母和数字）":"New password (8–64 characters, letters and digits)","无论是活动投放、社媒内容还是短信触达，短链都让表达更干净。":"From campaigns and social posts to SMS outreach, short links keep every message clean.","暂无活跃的登录设备。":"No active signed-in devices.","暴恐内容":"Violence / terrorism","更多":"More","更多操作":"More actions","最多 100 条":"Up to 100","最多一次生成 100 条":"Up to 100 links per batch","最大访问次数":"Max visits","最大访问次数（可选，1=一次性）":"Max visits (optional, 1 = one-time)","最近生成":"Recently created","有":"You have","有效期":"Expiry","服务指标":"Service metrics","服务按「现状」提供。因不可抗力、网络运营商故障、目标网站变更导致的服务中断或短链失效，本站不承担赔偿责任。短链由用户生成，目标网站内容与本站无关。":"The service is provided “as is”. We are not liable for outages or broken links caused by force majeure, carrier failures or destination changes. Links are created by users; destination content is unrelated to this site.","木马病毒":"Malware","木马病毒下载、挖矿脚本、CSRF/ XSS 攻击页、钓鱼表单":"Malware downloads, mining scripts, CSRF/XSS attack pages, phishing forms","本人全部短链的点击趋势、来源与地域分布":"Click trends, referrers and geography across all your links","本协议修订后在本页发布即生效；继续使用视为接受修订。不同意修订的，应停止使用并注销账号。":"Revised terms take effect when published on this page; continued use means acceptance. If you disagree, stop using the site and close your account.","本地二维码":"Local QR","本政策更新后将在本页发布并更新生效日期；重大变更将在站点首页公告。":"Updates are published on this page with a new effective date; major changes are announced on the homepage.","本机记录":"Local history","本站仅使用":"This site uses only","本站使用必要的会话 Cookie 保障登录与安全功能，不使用第三方追踪 Cookie。":"This site uses essential session cookies for sign-in and security, with no third-party tracking cookies.","本站提供网址缩短、跳转与点击统计服务。短链仅做地址映射与跳转，":"This site provides URL shortening, redirection and click analytics. Short links only map and redirect addresses and","本站程序为开源项目（MIT 许可，见 GitHub 仓库）；站点设计、商标与文档的权利归运营者所有。":"The program is open source (MIT license, see the GitHub repository); rights to site design, trademarks and documentation belong to the operator.","条你在本机生成的游客短链，登录后可保存到账号统一管理。":"guest links created on this device — sign in to save them to your account.","条短链将在 7 天内到期，建议及时续期或导出备份。":"links expiring within 7 days — renew or export a backup soon.","来源类型":"Referrer types","查看 API 文档":"View API docs","查看当前账号已登录的设备；发现不认识的设备时请立即退出并修改密码。":"Devices currently signed in to this account; sign out unknown devices immediately and change your password.","查看源码与更新记录":"Browse the source and changelog","查看点击趋势、来源与地域分布，让每次分享都有据可查。":"Track click trends, referrers and geography so every share is measurable.","查询举报处理结果":"Check report status","查询处理结果":"Check outcome","查询接口：":"Lookup endpoint:","查询编号":"Ticket number","标题（可选）":"Title (optional)","核心能力":"Core capabilities","概览":"Overview","正在生成…":"Creating…","正在验证邮箱…":"Verifying email…","正文请包含":"Include in the body","每行一个":"One per line","每行一个网址，最多 100 条":"One URL per line, up to 100","每行一条：":"One per line:","每行粘贴一个网址":"Paste one URL per line","每行粘贴一个网址，登录会员后可一次生成多条短链，结果逐条展示，成功链接自动进入「最近生成」。":"Paste one URL per line; signed-in members can create many links at once with per-row results, and successful links land in “Recently created”.","永久":"Forever","永久免费 · 注册即用":"Free forever · Just sign up","永久有效":"Never expires","沟通。":"channel.","没有失败行需要重试":"No failed rows to retry","注册会员":"Member registration","注册会员应提供真实有效的邮箱并自行保管密码；不得出租、出借账号；因账号保管不善造成的损失由用户自行承担。本站可对长期不活跃或违规账号暂停或终止服务。":"Members must provide a valid email and keep their password secure, and may not rent or lend accounts; losses from poor account security are the user's responsibility. We may suspend or terminate inactive or abusive accounts.","注册即用":"Free account","注册成功，但验证邮件发送失败：请到会员中心「重新发送验证邮件」，或联系管理员配置邮件服务":"Registered, but the verification email failed: resend it from Member Center or ask an administrator to configure mail.","注册成功，验证邮件已发送至您的邮箱（24 小时内有效），验证后可解锁批量生成":"Registered — a verification email (valid 24 hours) has been sent; verify to unlock batch creation","注册邮箱":"Registered email","注销后无法登录，点击明细与审计记录保留":"After closing you cannot sign in; click details and audit logs are retained","注销后：账号无法登录、全部登录令牌立即失效、该账号名下所有短链停止跳转。点击明细与审计记录保留，如需彻底删除请联系管理员。":"After closing: sign-in stops, all tokens are revoked and every link under the account stops redirecting. Click details and audit logs are retained; contact an administrator for permanent deletion.","注销账号":"Close account","流程在 48 小时内响应。处置记录纳入审计日志。":"process. Enforcement records are written to audit logs.","清空":"Clear","滥用服务":"Service abuse","点击":"Clicks","点击明细":"Click details","点击统计与来源分析":"Click analytics and referrer analysis","点击趋势":"Click trend","状态":"Status","现在可以正常使用会员中心全部功能。":"You can now use all Member Center features.","生成失败":"Creation failed","生成失败，请稍后再试":"Creation failed — try again later","生成密钥失败":"Failed to generate secret","生成的短链接":"Generated short link","生成短链":"Create link","生成短链接":"Shorten URL","生成结果":"Results","生效日期：2026 年 9 月 12 日 · 注册或使用本站即视为同意本协议":"Effective: September 12, 2026 · Registering for or using this site means you accept these terms","生效日期：2026 年 9 月 12 日 · 适用于本站全站及会员服务":"Effective: September 12, 2026 · Applies to the whole site and member services","生效时间":"Start time","生效时间（可选）":"Start time (optional)","用户协议":"Terms of Service","用户协议 - 短网址":"Terms of Service - Short URL","用户名":"Username","用户名 2-32 位":"Username must be 2–32 characters","用户名、邮箱、密码哈希（bcrypt 加密存储，不存明文）":"Username, email, password hash (bcrypt, never plaintext)","用户名、邮箱、密码哈希（bcrypt，不存明文）":"Username, email, password hash (bcrypt, never plaintext)","登录 / 注册":"Sign in / Sign up","登录与会话":"Sign-in and sessions","登录会员中心":"Sign in to Member Center","登录会员账号后使用，输入内容会自动暂存":"Sign in to use it; your input is saved as a draft","登录密码":"Password","登录成功":"Signed in","登录时除密码外还需输入身份验证器 App 的 6 位动态码，防止密码泄露后被登录。":"Sign-in also requires the 6-digit code from your authenticator app, protecting the account if the password leaks.","登录设备":"Signed-in devices","登录邮箱":"Sign-in email","的短地址":"short addresses","盗版侵权":"Piracy / infringement","盗版资源、商业秘密泄露、名誉侵权":"Piracy, trade-secret leaks, defamation","目标网址":"Destination URL","目标网址、IP 地址、User-Agent、创建时间":"Destination URL, IP address, User-Agent, creation time","目标网址、标题、创建时间、有效期、分组、访问计数（不含访客个人标识）":"Destination URL, title, creation time, expiry, group, visit count (no visitor identifiers)","目的":"Purpose","短码、访问时间、IP 地址、User-Agent、Referer、解析后的国家/地区":"Code, visit time, IP address, User-Agent, Referer, resolved country/region","短码仅支持小写字母和数字":"Custom codes allow lowercase letters and digits only","短网址":"Short URL","短网址生成 - 免费在线缩短链接":"Free URL Shortener — Shorten Links Online","短网址首页":"Short URL home","短链创建成功":"Short link created","短链卡片列表":"Short link cards","短链域名":"Short-link domain","短链总数":"Total links","短链若已过期，请联系发给你链接的人重新生成。":"If a short link has expired, ask the person who shared it to create a new one.","短链被访问":"Link visits","短链记录":"Link records","确定退出除当前设备外的所有登录设备吗？这些设备将立即需要重新登录。":"Sign out all other devices? They will need to sign in again immediately.","确认修改":"Confirm change","确认新密码":"Confirm new password","确认注销":"Confirm closure","示例":"Examples","示例短链":"Example link","社媒与内容":"Social & content","秒级生成":"Generate in ms","管理个人资料、邮箱验证与登录安全":"Manage profile, email verification and sign-in security","管理后台":"Admin console","类别":"Category","粘贴即缩短，响应速度 <100ms，不等待、不刷新。":"Paste and shorten in under 100ms — no waiting, no refresh.","粘贴新的目标网址":"Paste the new destination URL","粘贴网址，立即缩短":"Paste a URL, shorten instantly","粘贴长网址":"Paste a long URL","粘贴长网址，例如 https://example.com/very/long/path":"Paste a long URL, e.g. https://example.com/very/long/path","累计点击":"Total clicks","结果支持逐条复制与错误原因回显":"Copy each result and see why a row failed","给这条短链起个名字":"Give this link a name","统计":"Stats","统计周期":"Period","继续访问即表示同意，详见":"By continuing you agree to our","续期 30 天":"Renew 30 days","续期失败":"Renewal failed","维持登录态与安全校验":"Maintain sign-in state and security checks","编辑":"Edit","编辑短链":"Edit link","缩短网址,网址压缩,网址缩短,短网址,短域名,短地址,短URL,免费缩短网址,短链接生成器,短网址生成,免费缩址,域名伪装,域名转向,网站推广,短链接,长网址变短网址":"url shortener,short url,short link,link shortener,free url shortener,shorten url,custom alias,qr code,batch shorten","网址列表":"URL list","网站":"Website","网络异常，请稍后再试":"Network error — try again later","联系我们":"Contact us","自定义短码":"Custom code","自定义短码与访问密码":"Custom codes and access passwords","自定义短码（可选）":"Custom code (optional)","色情低俗":"Pornography / adult content","获取标题":"Fetch title","获取源码":"Get the source","营销活动":"Marketing campaigns","补充说明":"Details","被举报的短链或短码":"Reported short link or code","被举报短码、目标网址、违规类型、举报说明、可选联系方式、举报 IP":"Reported code, destination URL, violation type, description, optional contact, reporter IP","被举报短码或短链地址、违规类型、举报说明、选填联系方式、举报人 IP":"Reported code or short URL, violation type, description, optional contact, reporter IP","被举报短链（如 https://你的域名/xxxxxx）、违规类型、截图或说明、你的联系方式（可选）":"The reported short link (e.g. https://your-domain/xxxxxx), violation type, screenshots or details, and your contact (optional)","让落地页链接更短、更可信":"Make landing-page links shorter and more trustworthy","记录保存在本机浏览器里，关掉页面也能找回；清空或换设备后即不可见。":"History is stored in this browser and survives closing the page; clearing it or switching devices hides it.","设置后访问需先输密码":"Visitors must enter this password first","设置新密码":"Set new password","访客需输入此密码才能跳转。留空表示不设密码。":"Visitors must enter this password to continue. Leave blank for no password.","访问 IP、User-Agent、Referer、时间":"Visitor IP, User-Agent, Referer, time","访问密码":"Access password","访问密码错误":"Wrong password","访问密码（可选）":"Access password (optional)","访问短链 ↗":"Visit short link ↗","访问设备":"Devices","诈骗钓鱼":"Scams / phishing","该账号已开启两步验证：输入验证器 App 中的 6 位动态码，或使用任一未用过的恢复码。":"Two-step verification is enabled: enter the 6-digit code from your authenticator app or an unused recovery code.","该链接已过期":"This link has expired","说明":"Details","说明：本承诺为人工处置时限，非自动审核。":"Note: this is a human-handling timeframe, not automated review.","请先粘贴至少一个网址":"Paste at least one URL first","请先阅读并同意《用户协议》与《隐私政策》":"Please read and accept the Terms of Service and Privacy Policy","请再次输入新密码":"Enter the new password again","请描述具体违规情况（最多 500 字，选填）":"Describe the violation (up to 500 characters, optional)","请求过于频繁，请稍后再试":"Too many requests — try again later","请立即保存以下恢复码":"Save these recovery codes now","请输入 6 位动态验证码，或使用一个恢复码":"Enter a 6-digit code or a recovery code","请输入 6 位动态验证码，或使用恢复码":"Enter the 6-digit code or a recovery code","请输入一个有效的网址":"Enter a valid URL","请输入两步验证码":"Enter the two-step code","请输入密码":"Enter the password","请输入当前登录密码":"Enter your current password","请输入新密码":"Enter a new password","请输入注册邮箱":"Enter your registered email","请输入用户名":"Enter your username","请输入网址":"Enter a URL","请输入自定义短码":"Enter a custom code","请输入要缩短的网址":"Enter a URL to shorten","请输入邮箱":"Enter your email","请输入验证器 App 显示的 6 位验证码":"Enter the 6-digit code shown in the authenticator app","请选择违规类型":"Select a violation type","账号体系与批量/统计功能":"Account system and batch/analytics features","账号信息":"Account information","账号设置 · 修改密码":"Account settings · Change password","账号设置 · 修改邮箱":"Account settings · Change email","账户":"Account","账户设置":"Account settings","赌博博彩":"Gambling","赌博博彩、色情低俗、暴恐、诈骗钓鱼、木马病毒、盗版侵权、以及其他违反法律法规的内容。":"Gambling, pornography, violence and terrorism, scams and phishing, malware, piracy and other content that violates the law.","赌博（菠菜）、色情、暴恐、毒品、枪支、诈骗、钓鱼仿冒":"Gambling, pornography, violence/terrorism, drugs, firearms, scams, phishing","超过上述期限的记录将被自动删除或匿名化，不再用于任何目的。法律法规另有强制留存要求的，从其规定。":"Records beyond these periods are deleted or anonymized automatically and used for no purpose. Where law requires longer retention, those rules apply.","跳到主要内容":"Skip to main content","输入 DELETE":"Type DELETE","输入新的访问密码（最多 72 字节）":"Enter a new access password (up to 72 bytes)","近 30 天":"Last 30 days","近 30 天新增":"New in last 30 days","近 7 天":"Last 7 days","返回首页":"Back to home","返回首页生成短链":"Back to home to create a short link","进入用户中心":"Open member center","违法举报":"Abuse reports","违法举报记录":"Abuse report records","违法信息举报":"Report abuse","违法信息举报 - 短网址":"Report Abuse - Short URL","违法犯罪信息":"Illegal content","违规内容复核与处置、向举报人反馈结果（处理结论与对外说明；举报人可凭查询编号自查，站点也可能按 SMTP 配置向你留下的邮箱发送处理结果通知）":"Review and handle abusive content and notify the reporter (conclusion and public notes; the reporter can check with the ticket number, and the site may email the address you left per its SMTP settings)","违规类型":"Violation type","退出":"Sign out","退出其他设备":"Sign out other devices","退出该设备":"Sign out this device","适用场景":"Use cases","选择短链":"Select link","通道":"Channel","遇到问题，或想一起改进？":"Having trouble, or want to make it better together?","邮件主题格式":"Email subject format","邮箱":"Email","邮箱或其他联系方式（选填，用于反馈处理结果）":"Email or other contact (optional, for outcome feedback)","邮箱验证成功！":"Email verified!","重新生成恢复码":"Regenerate recovery codes","重置失败":"Reset failed","重置密码":"Reset password","重置邮件已发送，请查收邮箱（30 分钟内有效）":"Reset email sent — check your inbox (valid for 30 minutes)","重置链接无效":"Reset link is invalid","链接不存在或已失效":"Link not found or inactive","链接可能已失效、被删除，或地址输入有误。":"The link may be expired or deleted, or the address was mistyped.","随时修改目标地址而不换码":"Change the destination anytime without changing the code","隐私事宜与个人信息权利请求：":"Privacy matters and personal-information requests:","隐私政策":"Privacy Policy","隐私政策 - 短网址":"Privacy Policy - Short URL","隐藏二维码":"Hide QR code","需注册":"Account required","页面不存在 - 404 | DWZ 短网址":"Page not found - 404 | DWZ ShortURL","预览会计入点击统计":"Previewing counts as a click","首页":"Home","验证后可解锁批量生成":"Verify to unlock batch creation","验证失败":"Verification failed","验证链接无效":"Verification link is invalid","默认域名":"Default domain","默认留存":"Default retention","（会话与登录态），不使用第三方追踪 Cookie、不投放广告。你可以通过浏览器设置清除 Cookie，清除后需重新登录。":"(session and sign-in state). We use no third-party tracking cookies and serve no ads. You can clear cookies in your browser; you will need to sign in again.","（如 ），请妥善保存。凭该编号可查询处理状态与结果，查询只返回处理结论与说明，不会显示举报人 IP、联系方式等隐私信息。":" (e.g. ), so keep it safe. Use it to check the status and outcome; lookups only return the conclusion and notes, never the reporter's IP or contact details.","（超期由夜间清理任务删除）":" (deleted by the nightly cleanup task after expiry)","（超期由夜间清理任务按分区删除）":" (expired partitions are dropped by the nightly cleanup task)","（部署时替换为自有邮箱）":" (replace with your own address when deploying)","，并提升账号安全。":", and improve account security.","，或邮箱 （部署时替换为自有邮箱）。我们将在":"or email (replace with your own address when deploying). We will respond","；目标网站的内容、安全与合法性由其运营者负责。":"; destination content, safety and legality are the responsibility of its operator.","查询参数透传":"Forward query params","转化追踪":"Conversion tracking","收起链接预览":"Hide link preview","链接预览（可选）":"Link preview (optional)","上传图片":"Upload image","增长选项":"Growth options","链接预览（Open Graph，可选）":"Link preview (Open Graph, optional)","条件跳转规则":"Conditional redirect rules","规则":"Rules","配置后，聊天软件 / 搜索引擎的链接预览爬虫会抓取这些 Open Graph 信息；普通访客仍直接 302 跳转；可上传 ≤512 KB 的 PNG / JPEG / WebP / GIF 图片":"When configured, chat apps and search engine preview crawlers read this Open Graph data; regular visitors are still redirected with 302. You can upload PNG / JPEG / WebP / GIF images up to 512 KB.","预览标题，如：春季新品发布会（≤120 字）":"Preview title, e.g. Spring launch event (≤120 chars)","预览描述（≤255 字）":"Preview description (≤255 chars)","预览图片地址 https://…（≤2048 字符）或点击右侧上传":"Preview image URL https://… (≤2048 chars) or upload on the right","填写内容":"Fill in content","预览校验":"Preview & validate","导入结果":"Import result","下一步：预览校验":"Next: preview & validate","上一步":"Back","返回修改":"Edit again","完成":"Done","下载失败明细 CSV":"Download failed rows (CSV)","可导入":"Importable","复用已有":"Reuse existing","已存在":"Exists","短码":"Code","自动生成":"Auto","校验说明":"Validation","共":"Total","预览不会写入数据；点击「确认导入」后才会真正创建短链。":"Preview writes nothing; links are only created after you confirm the import.","转化":"Conversions","开启「转化追踪」的本人短链带来的目标事件（注册、下单等）":"Conversion events (signups, orders, …) attributed to your own links with conversion tracking enabled","转化事件总数":"Total conversion events","转化价值合计":"Total conversion value","归因短链数":"Attributed links","查询":"Search","重置":"Reset","按事件汇总":"By event","按短链汇总":"By link","事件名":"Event","次数":"Count","价值合计":"Total value","转化事件明细":"Conversion events","时间":"Time","价值":"Value","页面地址":"Page URL","附加数据":"Metadata","暂无转化数据":"No conversions yet","暂无转化事件":"No conversion events yet","开始日期":"Start date","结束日期":"End date","事件名，如 signup":"Event name, e.g. signup","短码，如 abc123":"Code, e.g. abc123","关键词（短码 / 事件 / 页面地址）":"Keyword (code / event / page URL)","按事件名筛选":"Filter by event","按短码筛选":"Filter by code","按关键词筛选":"Filter by keyword","在短链编辑弹窗开启「转化追踪」后，落地页引入 /conv.js 并调用 dwzTrack('事件名', { value, currency }) 即可把注册、下单等目标事件归因回你的短链。":"Enable \"Conversion tracking\" in the link edit dialog, include /conv.js on the landing page and call dwzTrack('event', { value, currency }) to attribute signups and orders back to your links."};
  var KEY = 'dwz_locale';
  var SKIP = 'script, style, noscript, code, pre, textarea, [data-no-i18n], [contenteditable="true"]';
  var ATTRS = ['placeholder', 'title', 'aria-label', 'alt'];
  var META_SELECTOR = 'meta[name="description"], meta[property="og:title"], meta[property="og:description"], meta[property="og:image:alt"], meta[name="twitter:title"], meta[name="twitter:description"]';

  function readStoredLocale() {
    try {
      var v = localStorage.getItem(KEY);
      if (v === 'en-US' || v === 'zh-CN') return v;
    } catch (e) { /* storage blocked */ }
    var m = null;
    try { m = String(document.cookie || '').match(/(?:^|;\s*)dwz_locale=(en-US|zh-CN)/); } catch (e) { m = null; }
    if (m) return m[1];
    return null;
  }

  // Pages declare their natural language via <html lang>. Without a stored
  // preference the page language wins (so api.en.html stays English instead of
  // being "translated" by a zh -> en dictionary).
  var pageLang = String((document.documentElement && document.documentElement.lang) || '').toLowerCase().indexOf('en') === 0 ? 'en-US' : 'zh-CN';
  var stored = readStoredLocale();
  var locale = stored || pageLang;

  // Fully translated companion pages (api.html <-> api.en.html) declare each
  // other with <link rel="alternate" hreflang>. When switching language, go to
  // the companion page instead of dictionary-translating DOM text nodes.
  function alternateFor(target) {
    var links = document.querySelectorAll('link[rel="alternate"][hreflang]');
    for (var i = 0; i < links.length; i++) {
      var hl = String(links[i].getAttribute('hreflang') || '').toLowerCase();
      var hit = target === 'en-US' ? (hl === 'en' || hl.indexOf('en-') === 0) : (hl === 'zh' || hl.indexOf('zh-') === 0);
      if (hit) return links[i].getAttribute('href');
    }
    return null;
  }

  function storeLocale(next) {
    try { localStorage.setItem(KEY, next); } catch (e) { /* ignore */ }
    try { document.cookie = KEY + '=' + next + ';path=/;max-age=31536000;SameSite=Lax'; } catch (e) { /* ignore */ }
  }

  function lookup(raw) {
    if (!raw) return null;
    var trimmed = String(raw).trim();
    if (!trimmed) return null;
    if (!Object.prototype.hasOwnProperty.call(DICT, trimmed)) return null;
    var hit = DICT[trimmed];
    var idx = raw.indexOf(trimmed);
    if (idx < 0) return hit;
    return raw.slice(0, idx) + hit + raw.slice(idx + trimmed.length);
  }

  function translateNode(node) {
    if (locale !== 'en-US' || !node) return;
    if (node.nodeType === 3) {
      var p = node.parentNode;
      if (p && p.nodeType === 1 && p.matches && p.matches(SKIP)) return;
      var raw = node.nodeValue || '';
      var tr = lookup(raw);
      if (tr && tr !== raw) node.nodeValue = tr;
      return;
    }
    if (node.nodeType !== 1) return;
    var el = node;
    if (el.matches && el.matches(SKIP)) return;
    for (var i = 0; i < ATTRS.length; i++) {
      var a = ATTRS[i];
      var val = el.getAttribute(a);
      if (val) {
        var tv = lookup(val);
        if (tv && tv !== val) el.setAttribute(a, tv);
      }
    }
    if (!document.createTreeWalker) return;
    var walker = document.createTreeWalker(el, NodeFilter.SHOW_TEXT);
    var cur;
    while ((cur = walker.nextNode())) {
      var pp = cur.parentNode;
      if (pp && pp.nodeType === 1 && pp.matches && pp.matches(SKIP)) continue;
      var text = cur.nodeValue || '';
      var translated = lookup(text);
      if (translated && translated !== text) cur.nodeValue = translated;
    }
  }

  function translateHead() {
    var title = document.querySelector('title');
    if (title) {
      var rawTitle = title.textContent || '';
      var tt = lookup(rawTitle);
      if (tt && tt !== rawTitle) title.textContent = tt;
    }
    var metas = document.querySelectorAll(META_SELECTOR);
    for (var i = 0; i < metas.length; i++) {
      var c = metas[i].getAttribute('content') || '';
      var mc = lookup(c);
      if (mc && mc !== c) metas[i].setAttribute('content', mc);
    }
    var og = document.querySelector('meta[property="og:locale"]');
    if (og) og.setAttribute('content', 'en_US');
  }

  function translateNow() {
    if (locale !== 'en-US' || pageLang === 'en-US' || !document.body) return;
    document.documentElement.lang = 'en';
    translateHead();
    translateNode(document.body);
    if (window.MutationObserver && !window.__dwzPublicI18nObs) {
      window.__dwzPublicI18nObs = new MutationObserver(function (mutations) {
        for (var i = 0; i < mutations.length; i++) {
          var m = mutations[i];
          if (m.type === 'characterData') {
            var parent = m.target.parentNode;
            if (!(parent && parent.nodeType === 1 && parent.matches && parent.matches(SKIP))) {
              var raw = m.target.nodeValue || '';
              var tr = lookup(raw);
              if (tr && tr !== raw) m.target.nodeValue = tr;
            }
          } else if (m.type === 'childList') {
            for (var j = 0; j < m.addedNodes.length; j++) translateNode(m.addedNodes[j]);
          }
        }
      });
      window.__dwzPublicI18nObs.observe(document.body, { childList: true, subtree: true, characterData: true });
    }
  }

  function updateSwitch() {
    var b = document.getElementById('dwz-lang-switch');
    if (!b) return;
    b.textContent = locale === 'en-US' ? '中文' : 'English';
    // Use title (not aria-label): the accessible name falls back to the visible
    // text, satisfying axe label-content-name-mismatch and staying bilingual.
    b.title = locale === 'en-US' ? 'Switch to Chinese' : 'Switch to English';
  }

  function createSwitch() {
    if (!document.body || document.getElementById('dwz-lang-switch')) return;
    var b = document.createElement('button');
    b.id = 'dwz-lang-switch';
    b.type = 'button';
    b.setAttribute('data-no-i18n', '1');
    // CSSOM style assignment (not a markup style attribute): works under the
    // strict style-src CSP used by the public pages.
    b.style.position = 'fixed';
    b.style.right = '16px';
    b.style.bottom = '16px';
    b.style.zIndex = '2147483000';
    b.style.padding = '8px 14px';
    b.style.borderRadius = '999px';
    b.style.border = '1px solid rgba(15, 23, 42, 0.18)';
    b.style.background = '#ffffff';
    b.style.color = '#0f172a';
    b.style.font = '600 12px/1 -apple-system, BlinkMacSystemFont, "Segoe UI", sans-serif';
    b.style.cursor = 'pointer';
    b.style.boxShadow = '0 6px 20px rgba(15, 23, 42, 0.14)';
    b.addEventListener('click', function () {
      var next = locale === 'en-US' ? 'zh-CN' : 'en-US';
      storeLocale(next);
      var alt = next !== pageLang ? alternateFor(next) : null;
      if (alt) {
        window.location.href = alt;
        return;
      }
      window.location.reload();
    });
    document.body.appendChild(b);
    updateSwitch();
  }

  function boot() {
    // A stored preference for a different language redirects to the fully
    // translated companion page when the current page declares one.
    if (stored && stored !== pageLang) {
      var companion = alternateFor(stored);
      if (companion && companion !== window.location.pathname) {
        window.location.replace(companion);
        return;
      }
    }
    translateNow();
    createSwitch();
  }

  window.DwzPublicI18n = {
    locale: locale,
    pageLang: pageLang,
    lookup: lookup,
    translateNode: translateNode,
    translateNow: translateNow,
    setLocale: function (next) {
      if (next !== 'en-US' && next !== 'zh-CN') return;
      storeLocale(next);
      window.location.reload();
    }
  };

  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', boot);
  } else {
    boot();
  }
})();
