import { fireEvent, screen } from '@testing-library/react';
import { Modal } from 'antd';
import { afterEach, describe, expect, it, vi } from 'vitest';

import PanelUpdateModal from '@/pages/index/PanelUpdateModal';
import type { RepoBuild } from '@/pages/index/PanelUpdateModal';
import { HttpUtil } from '@/utils';
import { renderWithProviders } from './test-utils';

let restoreUseModal = () => {};

const repo = {
  repo: 'McZeta1/3x-ui',
  currentBranch: 'feat/v2-3.12.0',
  currentCommit: '1111111',
  currentVersion: '3.12.0',
  selectedBranch: 'feat/v2-3.12.0',
  branches: ['main', 'feat/v2-3.12.0'],
  builds: [
    {
      commit: '2222222',
      sourceCommit: '2222222',
      version: '3.12.0',
      archive: 'updates/x-ui-linux-amd64.gz',
      sha256: 'a'.repeat(64),
    },
  ],
  latest: {
    commit: '2222222',
    sourceCommit: '2222222',
    version: '3.12.0',
    archive: 'updates/x-ui-linux-amd64.gz',
    sha256: 'a'.repeat(64),
  },
  updateAvailable: true,
  rollbackAvailable: true,
  backups: [],
  backupLimit: 5,
  backupDir: '/etc/x-ui/backups',
};

describe('panel update modal', () => {
  it('explains a backend that has no update channel', () => {
    renderWithProviders(
      <PanelUpdateModal
        open
        info={{
          currentVersion: '3.12.0',
          latestVersion: '3.12.0',
          updateAvailable: false,
        }}
        onClose={vi.fn()}
        onBusy={vi.fn()}
      />,
    );
    expect(
      screen.getByText(/frontend and backend appear to be from different builds/),
    ).toBeTruthy();
  });

  it('renders a closed channel whose lists are null', () => {
    const nullRepo = {
      ...repo,
      builds: null as unknown as RepoBuild[],
      branches: null as unknown as string[],
      backups: null as unknown as typeof repo.backups,
    };
    renderWithProviders(
      <PanelUpdateModal
        open
        info={{
          currentVersion: '3.12.0',
          latestVersion: '3.12.0',
          updateAvailable: false,
          repo: nullRepo,
        }}
        onClose={vi.fn()}
        onBusy={vi.fn()}
      />,
    );
    expect(screen.getByText('No published builds on this branch yet.')).toBeTruthy();
  });

  afterEach(() => {
    restoreUseModal();
    restoreUseModal = () => {};
    vi.mocked(HttpUtil.post).mockReset();
  });

  it('closes the confirmation before the repo update request finishes', () => {
    const confirm = vi.fn();
    const useModal = vi.spyOn(Modal, 'useModal').mockReturnValue([
      {
        confirm,
        error: vi.fn(),
        warning: vi.fn(),
      } as unknown as ReturnType<typeof Modal.useModal>[0],
      <span key="modal-context" />,
    ]);
    restoreUseModal = () => useModal.mockRestore();
    vi.mocked(HttpUtil.post).mockReturnValue(new Promise(() => {}));
    const onClose = vi.fn();
    const onBusy = vi.fn();
    renderWithProviders(
      <PanelUpdateModal
        open
        info={{
          channel: 'stable',
          currentVersion: '3.12.0',
          latestVersion: '3.13.0',
          updateAvailable: true,
          officialUpdateAvailable: true,
          repo,
        }}
        onClose={onClose}
        onBusy={onBusy}
      />,
    );

    fireEvent.click(screen.getByRole('button', { name: /Update to latest/ }));
    expect(confirm).toHaveBeenCalledOnce();
    const config = confirm.mock.calls[0]?.[0];
    if (!config?.onOk) throw new Error('Confirmation onOk handler was not registered');

    expect(config.onOk()).toBeUndefined();
    expect(onClose).toHaveBeenCalledOnce();
    expect(HttpUtil.post).toHaveBeenCalledWith('/panel/api/server/updatePanel', {
      branch: 'feat/v2-3.12.0',
      commit: '2222222',
    });
    expect(onBusy).toHaveBeenCalledWith({
      busy: true,
      tip: 'Installation is in progress, please do not refresh this page',
    });
  });
});
