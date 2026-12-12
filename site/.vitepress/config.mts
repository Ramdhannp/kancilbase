import { defineConfig, type DefaultTheme } from 'vitepress'

// Situs dokumentasi KancilBase: locale `en` (bawaan, di akar) dan `id` (di /id/).
// `base` mengikuti alamat GitHub Pages proyek (https://ramdhannp.github.io/kancilbase/);
// untuk pratinjau lokal di akar, jalankan dengan SITE_BASE=/.
const base = process.env.SITE_BASE ?? '/kancilbase/'

const sidebarId = (): DefaultTheme.Sidebar => [
  {
    text: 'Produksi',
    items: [{ text: 'Docker dan deploy', link: '/id/production/docker' }],
  },
  {
    text: 'Realtime',
    items: [
      { text: 'Realtime lewat SSE', link: '/id/reference/realtime-sse' },
      { text: 'Skema outbox realtime', link: '/id/reference/realtime-schema' },
    ],
  },
  {
    text: 'Plugin',
    items: [
      { text: 'Menulis plugin Go', link: '/id/reference/plugin-authoring' },
      { text: 'Hook plugin', link: '/id/reference/plugin-hooks' },
      { text: 'Skema _plugins', link: '/id/reference/plugins-schema' },
      { text: 'Plugin Midtrans', link: '/id/reference/plugin-midtrans' },
      { text: 'Plugin Xendit', link: '/id/reference/plugin-xendit' },
      { text: 'Plugin OTP WhatsApp', link: '/id/reference/plugin-otp-whatsapp' },
    ],
  },
]

// Halaman EN menyusul di P3-F2 dan P3-F3; sampai itu sidebar EN kosong.
const sidebarEn = (): DefaultTheme.Sidebar => []

export default defineConfig({
  title: 'KancilBase',
  base,
  cleanUrls: true,
  lastUpdated: false,
  // Tautan rusak membuat build gagal (dicek otomatis di CI). Hanya localhost yang dikecualikan.
  ignoreDeadLinks: [/^https?:\/\/localhost/],
  head: [['link', { rel: 'icon', href: `${base}favicon.svg` }]],

  locales: {
    root: {
      label: 'English',
      lang: 'en',
      description: 'The lightest open-source BaaS built on PostgreSQL.',
      themeConfig: {
        nav: [{ text: 'Home', link: '/' }],
        sidebar: sidebarEn(),
        outline: { label: 'On this page' },
        docFooter: { prev: 'Previous page', next: 'Next page' },
        darkModeSwitchLabel: 'Appearance',
        sidebarMenuLabel: 'Menu',
        returnToTopLabel: 'Return to top',
        langMenuLabel: 'Change language',
      },
    },
    id: {
      label: 'Bahasa Indonesia',
      lang: 'id',
      link: '/id/',
      description: 'BaaS open-source teringan di atas PostgreSQL.',
      themeConfig: {
        nav: [{ text: 'Beranda', link: '/id/' }],
        sidebar: { '/id/': sidebarId() },
        outline: { label: 'Di halaman ini' },
        docFooter: { prev: 'Halaman sebelumnya', next: 'Halaman berikutnya' },
        darkModeSwitchLabel: 'Tampilan',
        lightModeSwitchTitle: 'Beralih ke mode terang',
        darkModeSwitchTitle: 'Beralih ke mode gelap',
        sidebarMenuLabel: 'Menu',
        returnToTopLabel: 'Kembali ke atas',
        langMenuLabel: 'Ganti bahasa',
      },
    },
  },

  themeConfig: {
    logo: { src: '/favicon.svg', alt: 'KancilBase' },
    socialLinks: [{ icon: 'github', link: 'https://github.com/Ramdhannp/kancilbase' }],
    search: {
      provider: 'local',
      options: {
        locales: {
          id: {
            translations: {
              button: { buttonText: 'Cari', buttonAriaLabel: 'Cari' },
              modal: {
                displayDetails: 'Tampilkan detail',
                resetButtonTitle: 'Hapus pencarian',
                backButtonTitle: 'Tutup pencarian',
                noResultsText: 'Tidak ada hasil untuk',
                footer: {
                  selectText: 'pilih',
                  selectKeyAriaLabel: 'enter',
                  navigateText: 'pindah',
                  navigateUpKeyAriaLabel: 'panah atas',
                  navigateDownKeyAriaLabel: 'panah bawah',
                  closeText: 'tutup',
                  closeKeyAriaLabel: 'escape',
                },
              },
            },
          },
        },
      },
    },
    editLink: {
      pattern: 'https://github.com/Ramdhannp/kancilbase/edit/develop/site/:path',
    },
  },
})
