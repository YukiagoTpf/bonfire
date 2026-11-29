const fs = require('node:fs/promises');
const path = require('node:path');
const { randomUUID } = require('node:crypto');

class Spaces {
  constructor(root, storage) {
    this.file = path.join(root, 'spaces.json');
    this.storage = storage;
    this.records = [];
    this.desktopNotify = [];
    this.active = null;
    this.pending = Promise.resolve();
  }

  async load() {
    try {
      const raw = await fs.readFile(this.file);
      if (raw.length > 512 * 1024) throw new Error('invalid desktop spaces file');
      const doc = JSON.parse(raw);
      if (doc.version !== 1 || !Array.isArray(doc.spaces)) throw new Error('invalid desktop spaces file');
      this.records = doc.spaces.filter((record) => validRecord(record));
      if (Array.isArray(doc.desktopNotify)) {
        this.desktopNotify = this.records.filter(({ id, role }) => role === 'owner' && doc.desktopNotify.includes(id)).map(({ id }) => id);
      }
      this.active = this.find(doc.active)?.id ?? this.records[0]?.id ?? null;
    } catch (error) {
      if (error.code !== 'ENOENT') throw error;
    }
  }

  find(id) {
    return this.records.find((entry) => entry.id === id);
  }

  view() {
    return {
      active: this.active,
      spaces: this.records.map(({ id, label, origin, deviceId, role }) => ({ id, label, origin, deviceId, role })),
    };
  }

  async ready() {
    if (!(await this.storage.isAsyncEncryptionAvailable())) throw new Error('系统凭据存储不可用');
  }

  async token(record) {
    await this.ready();
    const sealed = Buffer.from(record.sealed, 'base64');
    let opened = await this.storage.decryptStringAsync(sealed);
    if (opened.shouldReEncrypt) opened = await this.storage.decryptStringAsync(sealed);
    if (typeof opened.result !== 'string' || !/^[A-Za-z0-9_-]{1,256}$/.test(opened.result)) {
      throw new Error('这个 Firelink 需要重新配对');
    }
    return opened.result;
  }

  add(space) {
    return this.change(async () => {
      const { token, ...record } = space;
      if (this.records.length >= 16 && !this.find(record.id)) throw new Error('已达 Firelink 空间上限');
      record.sealed = Buffer.from(await this.storage.encryptStringAsync(token)).toString('base64');
      const next = this.find(record.id)
        ? this.records.map((item) => item.id === record.id ? record : item)
        : [...this.records, record];
      await this.save(next, record.id, this.desktopNotify.filter((id) => id !== record.id));
    });
  }

  activate(id) {
    return this.change(async () => {
      if (!this.find(id)) throw new Error('这个 Firelink 已经移除了');
      if (this.active !== id) await this.save(this.records, id);
    });
  }

  forget(id, expected) {
    return this.change(async () => {
      const current = this.find(id);
      if (!current || (expected && current !== expected)) return false;
      const next = this.records.filter((item) => item.id !== id);
      await this.save(next, this.active === id ? (next[0]?.id ?? null) : this.active, this.desktopNotify.filter((key) => key !== id));
      return true;
    });
  }

  setDesktopNotify(record, enabled) {
    return this.change(async () => {
      if (this.find(record.id) !== record || record.role !== 'owner') return;
      const next = this.desktopNotify.filter((id) => id !== record.id);
      if (enabled) next.push(record.id);
      await this.save(this.records, this.active, next);
    });
  }

  change(action) {
    const operation = this.pending.then(action);
    this.pending = operation.catch(() => {});
    return operation;
  }

  async save(spaces, active, desktopNotify = this.desktopNotify) {
    await fs.mkdir(path.dirname(this.file), { recursive: true });
    const stage = `${this.file}.${randomUUID()}.tmp`;
    try {
      await fs.writeFile(stage, JSON.stringify({ version: 1, spaces, active, desktopNotify }), { flag: 'wx', mode: 0o600 });
      await fs.rename(stage, this.file);
    } finally {
      await fs.rm(stage, { force: true });
    }
    this.records = spaces;
    this.active = active;
    this.desktopNotify = desktopNotify;
  }
}

function validRecord(record) {
  if (!record || typeof record.id !== 'string' || !/^[A-Za-z0-9_-]{1,128}$/.test(record.id) ||
      typeof record.deviceId !== 'string' || typeof record.label !== 'string' ||
      !['owner', 'limited'].includes(record.role) || typeof record.sealed !== 'string' ||
      typeof record.pin !== 'string' || typeof record.origin !== 'string') return false;
  try {
    const url = new URL(record.origin);
    return url.protocol === 'https:' && url.origin === record.origin;
  } catch {
    return false;
  }
}

module.exports = { Spaces };
