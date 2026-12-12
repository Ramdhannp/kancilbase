import { defineConfig, type DefaultTheme } from 'vitepress'

// Situs dokumentasi KancilBase: locale `en` (bawaan, di akar) dan `id` (di /id/).
// Situs tidak di-hosting: dibaca di folder site/ repositori atau dijalankan lokal
// (`cd site && npm ci && npm run dev`). `base` hanya menentukan awalan alamat pratinjau lokal
// (/kancilbase/); untuk pratinjau di akar, jalankan dengan SITE_BASE=/.
const base = process.env.SITE_BASE ?? '/kancilbase/'

// Satu daftar halaman untuk kedua bahasa: path sama persis, hanya judul yang berbeda. Memakai satu
// sumber menjaga struktur EN dan ID tidak menyimpang (pemeriksa terjemahan di CI melengkapinya).
type Page = { path: string; en: string; id: string }
type Group = { en: string; id: string; pages: Page[] }

const groups: Group[] = [
  {
    en: 'Guides',
    id: 'Panduan',
    pages: [
      { path: 'guide/quickstart', en: 'Quickstart', id: 'Quickstart' },
      { path: 'guide/collections', en: 'Collections and fields', id: 'Collections dan field' },
      { path: 'guide/rules', en: 'Access rules', id: 'Access rules' },
      { path: 'guide/auth', en: 'Auth', id: 'Auth' },
      { path: 'guide/files', en: 'Files and storage', id: 'Berkas dan storage' },
      { path: 'guide/hooks', en: 'JS hooks', id: 'JS hooks' },
      { path: 'guide/realtime', en: 'Realtime', id: 'Realtime' },
      { path: 'guide/plugins', en: 'Plugins', id: 'Plugin' },
      { path: 'guide/sdk', en: 'JS SDK', id: 'JS SDK' },
      { path: 'guide/cli', en: 'CLI reference', id: 'CLI reference' },
    ],
  },
  {
    en: 'Production',
    id: 'Produksi',
    pages: [
      { path: 'production/docker', en: 'Docker and deployment', id: 'Docker dan deploy' },
      { path: 'production/env', en: 'Environment reference', id: 'Referensi environment' },
      { path: 'production/migrations', en: 'Migrations on deploy', id: 'Migrasi saat deploy' },
      { path: 'production/proxy', en: 'Reverse proxy', id: 'Reverse proxy' },
      { path: 'production/cors', en: 'CORS', id: 'CORS' },
      { path: 'production/multi-instance', en: 'Multiple instances', id: 'Beberapa instance' },
      { path: 'production/observability', en: 'Observability', id: 'Observabilitas' },
      { path: 'production/logs', en: 'Request logs', id: 'Log request' },
      { path: 'production/housekeeping', en: 'Housekeeping', id: 'Pembersihan berkala' },
      { path: 'production/backup', en: 'Backup and restore', id: 'Backup dan restore' },
      { path: 'production/security', en: 'Security checklist', id: 'Checklist keamanan' },
    ],
  },
  {
    en: 'Reference',
    id: 'Referensi',
    pages: [
      { path: 'reference/realtime-sse', en: 'Realtime SSE channel', id: 'Kanal realtime SSE' },
      { path: 'reference/realtime-schema', en: 'Realtime outbox schema', id: 'Skema outbox realtime' },
      { path: 'reference/plugin-authoring', en: 'Writing Go plugins', id: 'Menulis plugin Go' },
      { path: 'reference/plugin-hooks', en: 'Plugin hooks', id: 'Hook plugin' },
      { path: 'reference/plugins-schema', en: '_plugins schema', id: 'Skema _plugins' },
      { path: 'reference/plugin-midtrans', en: 'Midtrans plugin', id: 'Plugin Midtrans' },
      { path: 'reference/plugin-xendit', en: 'Xendit plugin', id: 'Plugin Xendit' },
      { path: 'reference/plugin-otp-whatsapp', en: 'WhatsApp OTP plugin', id: 'Plugin OTP WhatsApp' },
      { path: 'reference/benchmarks', en: 'Benchmarks vs PocketBase and Supabase', id: 'Benchmark vs PocketBase dan Supabase' },
    ],
  },
]

function sidebar(lang: 'en' | 'id'): DefaultTheme.SidebarItem[] {
  const prefix = lang === 'id' ? '/id' : ''
  return groups.map((g) => ({
    text: g[lang],
    items: g.pages.map((p) => ({ text: p[lang], link: `${prefix}/${p.path}` })),
  }))
}

export default defineConfig({
  title: 'KancilBase',
  base,
  cleanUrls: true,
  // site/README.md adalah dokumentasi pengembang folder ini, bukan halaman situs.
  srcExclude: ['README.md'],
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
        nav: [
          { text: 'Guides', link: '/guide/quickstart' },
          { text: 'Production', link: '/production/docker' },
          { text: 'Reference', link: '/reference/realtime-sse' },
        ],
        sidebar: { '/': sidebar('en') },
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
        nav: [
          { text: 'Panduan', link: '/id/guide/quickstart' },
          { text: 'Produksi', link: '/id/production/docker' },
          { text: 'Referensi', link: '/id/reference/realtime-sse' },
        ],
        sidebar: { '/id/': sidebar('id') },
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
