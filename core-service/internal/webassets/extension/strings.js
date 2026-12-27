// The few words of the button, in the languages of the dashboard.
var tgdlText = (() => {
    const all = {
        en: {
            unsent: 'Unsent messages',
            save: 'Save to my server', saving: 'Saving…', queued: 'Added to your server', have: 'Already on your server', waiting: 'Being downloaded',
            menu: 'Save to my Telegram downloader', connect: 'Connect to your server', help: 'In your dashboard open Settings → Browser and apps, make a connection and paste it here.',
            paste: 'Paste the connection here', go: 'Connect', connected: 'Connected to {host}', disconnect: 'Disconnect', link: 'Link to a post', send: 'Save',
            BAD_PASTE: 'This is not a connection from the dashboard.', NO_ACCESS: 'The browser was not allowed to reach this address.', OFFLINE: 'The server does not answer.', NOT_CONNECTED: 'Not connected yet. Click the icon of the extension.',
            test: 'Test the connection', PLUGIN_NOT_CONNECTED: 'Not connected yet. Open the settings of this plugin and paste the connection.', OTHER_ACCOUNT: 'The accounts of your server do not have this message. Private chats need the same account there.',
            BAD_TOKEN: 'This connection was removed in the dashboard.', UNREADABLE: 'No account of your server can see this chat.', GONE: 'This post does not exist any more.', NO_MEDIA: 'There is no file in this post.', NO_LINK: 'No link to a post in here.',
            NO_ACCOUNT: 'Your server has no Telegram account yet.', CHAT_COMPLETED: 'This chat is marked as completed.', FLOOD_WAIT: 'Telegram asks to wait. Try again later.', SLOW: 'Telegram did not answer in time. Try again.', FAILED: 'It did not work.',
        },
        th: {
            unsent: 'ข้อความที่ถูกยกเลิก',
            save: 'เก็บเข้าเซิร์ฟเวอร์ของฉัน', saving: 'กำลังส่ง…', queued: 'ส่งเข้าเซิร์ฟเวอร์แล้ว', have: 'มีในเซิร์ฟเวอร์แล้ว', waiting: 'กำลังโหลดอยู่',
            menu: 'เก็บเข้าตัวโหลด Telegram ของฉัน', connect: 'เชื่อมกับเซิร์ฟเวอร์ของคุณ', help: 'เปิดหน้าเว็บของคุณ ไปที่ ตั้งค่า → เบราว์เซอร์และแอป สร้างการเชื่อมต่อ แล้วนำมาวางที่นี่',
            paste: 'วางการเชื่อมต่อที่นี่', go: 'เชื่อมต่อ', connected: 'เชื่อมกับ {host} แล้ว', disconnect: 'ยกเลิกการเชื่อมต่อ', link: 'ลิงก์ของโพสต์', send: 'เก็บ',
            BAD_PASTE: 'ข้อความนี้ไม่ใช่การเชื่อมต่อจากหน้าตั้งค่า', NO_ACCESS: 'เบราว์เซอร์ยังไม่ได้รับอนุญาตให้เข้าที่อยู่นี้', OFFLINE: 'เซิร์ฟเวอร์ไม่ตอบ', NOT_CONNECTED: 'ยังไม่ได้เชื่อมต่อ กดที่ไอคอนของส่วนเสริม',
            test: 'ทดสอบการเชื่อมต่อ', PLUGIN_NOT_CONNECTED: 'ยังไม่ได้เชื่อมต่อ เปิดหน้าตั้งค่าของปลั๊กอินนี้แล้ววางการเชื่อมต่อ', OTHER_ACCOUNT: 'บัญชีในเซิร์ฟเวอร์ไม่มีข้อความนี้ แชตส่วนตัวต้องใช้บัญชีเดียวกันบนเซิร์ฟเวอร์',
            BAD_TOKEN: 'การเชื่อมต่อนี้ถูกลบจากหน้าตั้งค่าแล้ว', UNREADABLE: 'บัญชีในเซิร์ฟเวอร์ของคุณมองไม่เห็นแชตนี้', GONE: 'ไม่มีโพสต์นี้แล้ว', NO_MEDIA: 'โพสต์นี้ไม่มีไฟล์', NO_LINK: 'ไม่พบลิงก์ของโพสต์',
            NO_ACCOUNT: 'เซิร์ฟเวอร์ยังไม่มีบัญชี Telegram', CHAT_COMPLETED: 'แชตนี้ถูกตั้งว่าเก็บครบแล้ว', FLOOD_WAIT: 'Telegram ให้รอก่อน ลองใหม่ภายหลัง', SLOW: 'Telegram ตอบช้าเกินไป ลองอีกครั้ง', FAILED: 'ทำไม่สำเร็จ',
        },
        id: {
            unsent: 'Pesan yang ditarik',
            save: 'Simpan ke server saya', saving: 'Menyimpan…', queued: 'Ditambahkan ke server Anda', have: 'Sudah ada di server Anda', waiting: 'Sedang diunduh',
            menu: 'Simpan ke pengunduh Telegram saya', connect: 'Hubungkan ke server Anda', help: 'Di dasbor, buka Pengaturan → Browser dan aplikasi, buat koneksi, lalu tempel di sini.',
            paste: 'Tempel koneksi di sini', go: 'Hubungkan', connected: 'Terhubung ke {host}', disconnect: 'Putuskan', link: 'Tautan ke postingan', send: 'Simpan',
            BAD_PASTE: 'Ini bukan koneksi dari dasbor.', NO_ACCESS: 'Browser tidak diizinkan membuka alamat ini.', OFFLINE: 'Server tidak menjawab.', NOT_CONNECTED: 'Belum terhubung. Klik ikon ekstensi.',
            test: 'Uji koneksi', PLUGIN_NOT_CONNECTED: 'Belum terhubung. Buka pengaturan plugin ini dan tempel koneksinya.', OTHER_ACCOUNT: 'Akun di server Anda tidak punya pesan ini. Chat pribadi memerlukan akun yang sama di sana.',
            BAD_TOKEN: 'Koneksi ini sudah dihapus di dasbor.', UNREADABLE: 'Tidak ada akun di server Anda yang bisa melihat chat ini.', GONE: 'Postingan ini sudah tidak ada.', NO_MEDIA: 'Tidak ada file di postingan ini.', NO_LINK: 'Tidak ada tautan postingan.',
            NO_ACCOUNT: 'Server Anda belum punya akun Telegram.', CHAT_COMPLETED: 'Chat ini ditandai selesai.', FLOOD_WAIT: 'Telegram meminta menunggu. Coba lagi nanti.', SLOW: 'Telegram terlalu lama menjawab. Coba lagi.', FAILED: 'Tidak berhasil.',
        },
        zh: {
            unsent: '撤回的消息',
            save: '保存到我的服务器', saving: '正在保存…', queued: '已添加到您的服务器', have: '服务器上已有', waiting: '正在下载',
            menu: '保存到我的 Telegram 下载器', connect: '连接到您的服务器', help: '在控制台打开“设置 → 浏览器和应用”，创建一个连接并粘贴到这里。',
            paste: '在此粘贴连接', go: '连接', connected: '已连接到 {host}', disconnect: '断开连接', link: '帖子链接', send: '保存',
            BAD_PASTE: '这不是来自控制台的连接。', NO_ACCESS: '浏览器未获准访问此地址。', OFFLINE: '服务器没有响应。', NOT_CONNECTED: '尚未连接，请点击扩展图标。',
            test: '测试连接', PLUGIN_NOT_CONNECTED: '尚未连接。请打开此插件的设置并粘贴连接。', OTHER_ACCOUNT: '您服务器上的账号没有这条消息。私聊需要在服务器上使用同一账号。',
            BAD_TOKEN: '此连接已在控制台中删除。', UNREADABLE: '您服务器上的账号都看不到此聊天。', GONE: '此帖子已不存在。', NO_MEDIA: '此帖子中没有文件。', NO_LINK: '没有找到帖子链接。',
            NO_ACCOUNT: '您的服务器还没有 Telegram 账号。', CHAT_COMPLETED: '此聊天已标记为完成。', FLOOD_WAIT: 'Telegram 要求等待，请稍后再试。', SLOW: 'Telegram 未及时响应，请重试。', FAILED: '操作失败。',
        },
    };
    const words = all[(navigator.language || 'en').slice(0, 2).toLowerCase()] || all.en;
    return (key, vars = {}) => (words[key] || words.FAILED).replace(/\{(\w+)\}/g, (_, name) => vars[name] ?? '');
})();
