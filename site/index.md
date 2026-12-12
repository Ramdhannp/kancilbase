---
layout: home
title: KancilBase documentation
hero:
  name: KancilBase
  text: The lightest open-source BaaS built on PostgreSQL
  tagline: One static Go binary, an embedded admin UI, and PostgreSQL as the only dependency.
  actions:
    - theme: brand
      text: Quickstart
      link: /guide/quickstart
    - theme: alt
      text: Docker and deployment
      link: /production/docker
    - theme: alt
      text: GitHub
      link: https://github.com/Ramdhannp/kancilbase
features:
  - title: Collections and access rules
    details: Typed collections, REST CRUD with filter, sort, expand and fields, and per-operation rules compiled to parameterised SQL.
    link: /guide/collections
    linkText: Collections and fields
  - title: Auth, files, realtime
    details: Email/password and OAuth2, local, PostgreSQL and S3-compatible file storage, and Server-Sent Events with replay.
    link: /guide/auth
    linkText: Auth
  - title: Extensible
    details: JS hooks in kb_hooks/, compiled-in Go plugins, and the kancilbase JavaScript SDK.
    link: /guide/hooks
    linkText: JS hooks
---
