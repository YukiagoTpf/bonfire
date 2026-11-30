/// <reference types="vite/client" />

/** True in development, preview and static review builds: the gallery and fixtures are in (vite.config.ts). */
declare const BONFIRE_GALLERY: boolean;

/** True in `npm run build:review`: static self-contained review build with relative URLs and hash routes. */
declare const BONFIRE_REVIEW: boolean;

/** The dev server's device id for BONFIRE_DEV_TOKEN (vite.config.ts); "" in every build. */
declare const BONFIRE_DEV_DEVICE_ID: string;

/** What the page says it is in ClientHello.app_version: BONFIRE_VERSION at build time, else "dev". */
declare const BONFIRE_APP_VERSION: string;
