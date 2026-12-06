const { contextBridge, ipcRenderer, webUtils } = require('electron');

function listen(channel, callback) {
  const listener = (_event, value) => callback(value);
  ipcRenderer.on(channel, listener);
  return () => ipcRenderer.removeListener(channel, listener);
}

contextBridge.exposeInMainWorld('bonfireDesktop', {
  bootstrap: () => ipcRenderer.invoke('desktop:bootstrap'),
  applyUpdate: () => ipcRenderer.invoke('desktop:update-apply'),
  pair: (input) => ipcRenderer.invoke('desktop:pair', input),
  startSignIn: (input) => ipcRenderer.invoke('desktop:sign-in-start', input),
  waitForSignIn: (id) => ipcRenderer.invoke('desktop:sign-in-wait', id),
  cancelSignIn: () => ipcRenderer.invoke('desktop:sign-in-cancel'),
  switchSpace: (id) => ipcRenderer.invoke('desktop:switch', id),
  forget: () => ipcRenderer.invoke('desktop:forget'),
  onState: (listener) => listen('desktop:state', listener),
  onRoute: (listener) => listen('desktop:route', listener),
  connect: (id) => ipcRenderer.invoke('desktop:connect', id),
  send: (id, data) => ipcRenderer.send('desktop:send', id, data),
  disconnect: (id) => ipcRenderer.send('desktop:disconnect', id),
  onWire: (listener) => listen('desktop:wire', listener),
  connection: (connected, count, working, waiting) => ipcRenderer.send('desktop:connection', connected, count, working, waiting),
  localAction: (action) => ipcRenderer.invoke('desktop:local-action', action),
  openExternal: (url) => ipcRenderer.invoke('desktop:open-external', String(url)),
  copyText: (text) => ipcRenderer.invoke('desktop:copy-text', String(text)),
  pickFolder: () => ipcRenderer.invoke('desktop:pick-folder').then((picked) => (typeof picked === 'string' && picked ? picked : undefined)),
  pathForFile: (file) => {
    try { return webUtils.getPathForFile(file); }
    catch { return ''; }
  },
});
