/// <reference types="vite/client" />

/** True in development and the preview build: the gallery and fixtures are in (vite.config.ts). */
declare const BONFIRE_GALLERY: boolean;

/** The dev server's device id for BONFIRE_DEV_TOKEN (vite.config.ts); "" in every build. */
declare const BONFIRE_DEV_DEVICE_ID: string;

/** What the page says it is in ClientHello.app_version: BONFIRE_VERSION at build time, else "dev". */
declare const BONFIRE_APP_VERSION: string;
