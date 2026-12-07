// The demo's own texts, in the panel's seven languages. They are merged into
// vue-i18n's messages when a language is loaded (ui.js), so they stay out of
// the panel's locale files and out of the normal build.
export const messages = {
  en: {
    demo: {
      badge: 'Live demo',
      bar: 'Sample data, nothing you do is saved.',
      bar_short: 'Sample data, not saved.',
      install: 'Install Nefo',
      signed_out_title: 'You signed out of the demo',
      signed_out_text: 'The demo runs in your browser on sample data. Nothing you did was saved and no server was changed.',
      back: 'Back to the demo',
      website: 'Go to nefo.io',
    },
    errors: { demo_unavailable: 'Not available in the demo: this needs a real server.' },
  },
  vi: {
    demo: {
      badge: 'Bản demo',
      bar: 'Dữ liệu mẫu, mọi thao tác của bạn đều không được lưu.',
      bar_short: 'Dữ liệu mẫu, không được lưu.',
      install: 'Cài Nefo',
      signed_out_title: 'Bạn đã đăng xuất khỏi bản demo',
      signed_out_text: 'Bản demo chạy ngay trong trình duyệt với dữ liệu mẫu. Những gì bạn đã làm không được lưu và không máy chủ nào bị thay đổi.',
      back: 'Quay lại bản demo',
      website: 'Đến nefo.io',
    },
    errors: { demo_unavailable: 'Bản demo không làm được việc này: cần một máy chủ thật.' },
  },
  zh: {
    demo: {
      badge: '在线演示',
      bar: '示例数据，您的任何操作都不会保存。',
      bar_short: '示例数据，不会保存。',
      install: '安装 Nefo',
      signed_out_title: '您已退出演示',
      signed_out_text: '演示在您的浏览器中使用示例数据运行。您的操作没有被保存，也没有更改任何服务器。',
      back: '返回演示',
      website: '访问 nefo.io',
    },
    errors: { demo_unavailable: '演示中不可用：此操作需要真实的服务器。' },
  },
  es: {
    demo: {
      badge: 'Demo en vivo',
      bar: 'Datos de ejemplo, nada de lo que hagas se guarda.',
      bar_short: 'Datos de ejemplo, no se guarda.',
      install: 'Instalar Nefo',
      signed_out_title: 'Has cerrado sesión en la demo',
      signed_out_text: 'La demo funciona en tu navegador con datos de ejemplo. No se guardó nada de lo que hiciste y no se modificó ningún servidor.',
      back: 'Volver a la demo',
      website: 'Ir a nefo.io',
    },
    errors: { demo_unavailable: 'No disponible en la demo: hace falta un servidor real.' },
  },
  pt: {
    demo: {
      badge: 'Demonstração',
      bar: 'Dados de exemplo, nada do que você fizer é salvo.',
      bar_short: 'Dados de exemplo, nada é salvo.',
      install: 'Instalar o Nefo',
      signed_out_title: 'Você saiu da demonstração',
      signed_out_text: 'A demonstração roda no seu navegador com dados de exemplo. Nada do que você fez foi salvo e nenhum servidor foi alterado.',
      back: 'Voltar à demonstração',
      website: 'Ir para nefo.io',
    },
    errors: { demo_unavailable: 'Indisponível na demonstração: isto precisa de um servidor de verdade.' },
  },
  ru: {
    demo: {
      badge: 'Демо',
      bar: 'Пример данных, ваши действия не сохраняются.',
      bar_short: 'Пример данных, не сохраняется.',
      install: 'Установить Nefo',
      signed_out_title: 'Вы вышли из демо',
      signed_out_text: 'Демо работает в вашем браузере на примерах данных. Ничего из сделанного не сохранено, ни один сервер не изменён.',
      back: 'Вернуться в демо',
      website: 'Перейти на nefo.io',
    },
    errors: { demo_unavailable: 'Недоступно в демо: для этого нужен настоящий сервер.' },
  },
  id: {
    demo: {
      badge: 'Demo langsung',
      bar: 'Data contoh, apa pun yang Anda lakukan tidak disimpan.',
      bar_short: 'Data contoh, tidak disimpan.',
      install: 'Instal Nefo',
      signed_out_title: 'Anda keluar dari demo',
      signed_out_text: 'Demo berjalan di browser Anda dengan data contoh. Tidak ada yang Anda lakukan yang disimpan, dan tidak ada server yang diubah.',
      back: 'Kembali ke demo',
      website: 'Buka nefo.io',
    },
    errors: { demo_unavailable: 'Tidak tersedia di demo: ini memerlukan server sungguhan.' },
  },
}
