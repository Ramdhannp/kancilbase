---
layout: home
title: Dokumentasi KancilBase
hero:
  name: KancilBase
  text: BaaS open-source teringan di atas PostgreSQL
  tagline: Satu binary Go statis, admin UI tertanam, dan PostgreSQL sebagai satu-satunya dependensi.
  actions:
    - theme: brand
      text: Quickstart
      link: /id/guide/quickstart
    - theme: alt
      text: Docker dan deploy
      link: /id/production/docker
    - theme: alt
      text: GitHub
      link: https://github.com/Ramdhannp/kancilbase
features:
  - title: Collections dan aturan akses
    details: Collection bertipe, CRUD REST dengan filter, sort, expand dan fields, serta rule per operasi yang dikompilasi menjadi SQL berparameter.
    link: /id/guide/collections
    linkText: Collections dan field
  - title: Auth, berkas, realtime
    details: Email/password dan OAuth2, penyimpanan berkas lokal, PostgreSQL, atau kompatibel S3, dan Server-Sent Events dengan replay.
    link: /id/guide/auth
    linkText: Auth
  - title: Dapat diperluas
    details: JS hooks di kb_hooks/, plugin Go yang dikompilasi ke binary, dan SDK JavaScript kancilbase.
    link: /id/guide/hooks
    linkText: JS hooks
---
