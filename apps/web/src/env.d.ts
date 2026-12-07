interface ImportMetaEnv {
  readonly PUBLIC_APP_URL?: string;
  readonly PUBLIC_CONTACT_EMAIL?: string;
  readonly PUBLIC_ZIDI_HQ_URL?: string;
}

interface ImportMeta {
  readonly env: ImportMetaEnv;
}
