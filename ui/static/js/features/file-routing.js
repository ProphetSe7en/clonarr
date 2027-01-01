// Every import dialog recognises every kind of file Clonarr makes or reads
// (utils/file-kind.js). A file that belongs in another place gets a notice
// saying what it is and where it goes, and openFileHome takes it there: it
// closes the dialog, goes to the page that imports it and opens that dialog
// with the text filled in.
import { detectFileKind, fileKindNotice, FILE_KINDS } from '../utils/file-kind.js';

const waitForHash = () => new Promise(resolve => setTimeout(resolve, 60));

export default {
  state: {},
  methods: {
    // The notice for text in a dialog that takes the kinds in accepts, or
    // null when the text is one of them (or empty).
    fileNotice(text, accepts) {
      return fileKindNotice(text, accepts);
    },

    // The first uploaded file in files ({name, content}) that the dialog
    // does not take, as a notice naming the file, or null.
    fileListNotice(files, accepts) {
      for (const f of (files || [])) {
        const n = fileKindNotice(f.content, accepts);
        if (n) return { ...n, message: `${f.name}: ${n.message}`, text: f.content };
      }
      return null;
    },

    async openFileHome(text) {
      const d = detectFileKind(text);
      const target = FILE_KINDS[d.kind]?.target;
      if (!target) return;
      const app = d.app || this.activeAppType;

      this.showImportRuleModal = false;
      this.showImportModal = false;
      this.showImportCFModal = false;
      if (this.sandboxConfigModal) this.sandboxConfigModal.show = false;

      if (target === 'rule') {
        location.hash = this.navHref('profiles', { appType: app, profileTab: 'trash-profiles' });
        await waitForHash();
        this.openImportRuleModal();
        this.importRuleText = text;
      } else if (target === 'profile') {
        location.hash = this.navHref('advanced', { appType: app, advancedTab: 'builder' });
        await waitForHash();
        this.importResult = '';
        this.importError = false;
        this.importFiles = [];
        this.importIncludeFiles = [];
        this.importHasIncludes = false;
        this.importNameOverride = '';
        this.importMode = 'paste';
        this.importYaml = text;
        this.showImportModal = 'auto';
      } else if (target === 'sandbox') {
        location.hash = this.navHref('advanced', { appType: app, advancedTab: 'scoring' });
        await waitForHash();
        await this.openSandboxConfigModal(app);
        this.sandboxConfigModal.importText = text;
      } else if (target === 'cf') {
        location.hash = this.navHref('custom-formats', { appType: app });
        await waitForHash();
        this.openImportCFModal(app);
        this.importCFSource = 'json';
        this.importCFJsonText = text;
      } else if (target === 'backup') {
        location.hash = this.navHref('maintenance', { appType: app, maintenanceTab: 'backup' });
        await waitForHash();
        this.showToast('Use Upload on Backup & Restore to restore this backup.', 'info', 8000);
      }
    },
  },
};
