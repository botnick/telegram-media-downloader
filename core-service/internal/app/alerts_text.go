package app

import "strings"

// Alert texts, one per dashboard language. {name} parts are filled in by
// alertText; an unknown language uses English.
var alertTexts = map[string]map[string]string{
	"en": {
		"linked":        "✅ Connected. Alerts from Telegram Media Downloader will arrive here.",
		"test":          "✅ Test message from Telegram Media Downloader.",
		"disk_low":      "⚠️ Disk almost full: {free} left for downloads (alert set at {limit}).",
		"disk_paused":   "⛔ Downloads are paused: the disk has only {free} left. They continue on their own when at least {need} is free.",
		"disk_ok":       "✅ Disk space is fine again: {free} free.",
		"account":       "⛔ The Telegram account “{name}” was signed out, which stops monitoring for every account. Under Settings → Accounts, remove it and add it again.",
		"account_ok":    "✅ The Telegram account “{name}” is signed in again.",
		"monitor":       "⚠️ Monitoring has been down for more than {minutes} minutes and is still being restarted.\n{error}",
		"monitor_ok":    "✅ Monitoring is running again.",
		"backup":        "⚠️ {count} file(s) could not be backed up to “{name}”.\n{error}",
		"daily":         "📊 Last 24 hours ({date})",
		"daily_files":   "New files: {count} ({size})",
		"daily_none":    "No new files.",
		"daily_chat":    "• {name}: {count}",
		"daily_failed":  "Failed downloads: {count}",
		"daily_backup":  "Failed backups: {count}",
		"daily_waiting": "Waiting in the queue: {count}",
		"daily_free":    "Free disk space: {free}",
	},
	"th": {
		"linked":        "✅ เชื่อมต่อแล้ว การแจ้งเตือนจาก Telegram Media Downloader จะส่งมาที่นี่",
		"test":          "✅ ข้อความทดสอบจาก Telegram Media Downloader",
		"disk_low":      "⚠️ ดิสก์ใกล้เต็ม เหลือที่สำหรับดาวน์โหลด {free} (ตั้งเตือนไว้ที่ {limit})",
		"disk_paused":   "⛔ หยุดดาวน์โหลดชั่วคราว ดิสก์เหลือแค่ {free} จะโหลดต่อเองเมื่อมีที่ว่างอย่างน้อย {need}",
		"disk_ok":       "✅ พื้นที่ดิสก์กลับมาพอแล้ว ว่าง {free}",
		"account":       "⛔ บัญชี Telegram “{name}” หลุดออกจากระบบ ทำให้การเฝ้าติดตามหยุดทุกบัญชี ไปที่ ตั้งค่า → บัญชี ลบบัญชีนี้แล้วเพิ่มใหม่",
		"account_ok":    "✅ บัญชี Telegram “{name}” เข้าสู่ระบบแล้ว",
		"monitor":       "⚠️ การเฝ้าติดตามหยุดทำงานเกิน {minutes} นาทีแล้ว ระบบยังพยายามเริ่มใหม่อยู่\n{error}",
		"monitor_ok":    "✅ การเฝ้าติดตามกลับมาทำงานแล้ว",
		"backup":        "⚠️ สำรองไฟล์ไปยัง “{name}” ไม่สำเร็จ {count} ไฟล์\n{error}",
		"daily":         "📊 สรุป 24 ชั่วโมงที่ผ่านมา ({date})",
		"daily_files":   "ไฟล์ใหม่: {count} ({size})",
		"daily_none":    "ไม่มีไฟล์ใหม่",
		"daily_chat":    "• {name}: {count}",
		"daily_failed":  "ดาวน์โหลดไม่สำเร็จ: {count}",
		"daily_backup":  "สำรองไม่สำเร็จ: {count}",
		"daily_waiting": "รออยู่ในคิว: {count}",
		"daily_free":    "พื้นที่ดิสก์ว่าง: {free}",
	},
	"id": {
		"linked":        "✅ Terhubung. Peringatan dari Telegram Media Downloader akan dikirim ke sini.",
		"test":          "✅ Pesan uji dari Telegram Media Downloader.",
		"disk_low":      "⚠️ Disk hampir penuh: tersisa {free} untuk unduhan (batas peringatan {limit}).",
		"disk_paused":   "⛔ Unduhan dijeda: disk hanya tersisa {free}. Unduhan lanjut sendiri saat ada ruang minimal {need}.",
		"disk_ok":       "✅ Ruang disk sudah cukup lagi: {free} kosong.",
		"account":       "⛔ Akun Telegram “{name}” telah keluar, sehingga pemantauan berhenti untuk semua akun. Di Pengaturan → Akun, hapus akun ini lalu tambahkan lagi.",
		"account_ok":    "✅ Akun Telegram “{name}” sudah masuk lagi.",
		"monitor":       "⚠️ Pemantauan berhenti lebih dari {minutes} menit dan masih dicoba dimulai ulang.\n{error}",
		"monitor_ok":    "✅ Pemantauan berjalan lagi.",
		"backup":        "⚠️ {count} berkas gagal dicadangkan ke “{name}”.\n{error}",
		"daily":         "📊 24 jam terakhir ({date})",
		"daily_files":   "Berkas baru: {count} ({size})",
		"daily_none":    "Tidak ada berkas baru.",
		"daily_chat":    "• {name}: {count}",
		"daily_failed":  "Unduhan gagal: {count}",
		"daily_backup":  "Cadangan gagal: {count}",
		"daily_waiting": "Menunggu di antrean: {count}",
		"daily_free":    "Ruang disk kosong: {free}",
	},
	"zh-CN": {
		"linked":        "✅ 已连接。Telegram Media Downloader 的提醒将发送到这里。",
		"test":          "✅ 来自 Telegram Media Downloader 的测试消息。",
		"disk_low":      "⚠️ 磁盘即将写满：下载空间仅剩 {free}（提醒阈值 {limit}）。",
		"disk_paused":   "⛔ 下载已暂停：磁盘仅剩 {free}。可用空间达到 {need} 后会自动继续。",
		"disk_ok":       "✅ 磁盘空间已恢复：可用 {free}。",
		"account":       "⛔ Telegram 账号“{name}”已退出登录，所有账号的监控都会停止。请在“设置 → 账号”中移除该账号后重新添加。",
		"account_ok":    "✅ Telegram 账号“{name}”已重新登录。",
		"monitor":       "⚠️ 监控已停止超过 {minutes} 分钟，系统仍在尝试重新启动。\n{error}",
		"monitor_ok":    "✅ 监控已恢复运行。",
		"backup":        "⚠️ {count} 个文件未能备份到“{name}”。\n{error}",
		"daily":         "📊 过去 24 小时（{date}）",
		"daily_files":   "新文件：{count}（{size}）",
		"daily_none":    "没有新文件。",
		"daily_chat":    "• {name}：{count}",
		"daily_failed":  "下载失败：{count}",
		"daily_backup":  "备份失败：{count}",
		"daily_waiting": "队列中等待：{count}",
		"daily_free":    "磁盘可用空间：{free}",
	},
}

// alertText fills a template; args are name, value pairs.
func alertText(lang, key string, args ...string) string {
	text, ok := alertTexts[lang][key]
	if !ok {
		text = alertTexts["en"][key]
	}
	pairs := make([]string, 0, len(args))
	for i := 0; i+1 < len(args); i += 2 {
		pairs = append(pairs, "{"+args[i]+"}", args[i+1])
	}
	return strings.TrimSpace(strings.NewReplacer(pairs...).Replace(text))
}
