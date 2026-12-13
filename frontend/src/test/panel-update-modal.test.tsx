import { fireEvent, screen } from '@testing-library/react';
import { Modal } from 'antd';
import { afterEach, describe, expect, it, vi } from 'vitest';

import PanelUpdateModal from '@/pages/index/PanelUpdateModal';
import type { RepoBuild } from '@/pages/index/PanelUpdateModal';
import { HttpUtil, Msg, PromiseUtil } from '@/utils';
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
  it('explains a backend that has no update channel', async () => {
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
      await screen.findByText(/frontend and backend appear to be from different builds/),
    ).toBeTruthy();
  });

  it('retries the update channel when the initial page load had none', async () => {
    const getSpy = vi.mocked(HttpUtil.get);
    const originalGet = getSpy.getMockImplementation();
    getSpy.mockResolvedValueOnce(
      new Msg(true, '', {
        currentVersion: '3.12.0',
        latestVersion: '3.12.0',
        updateAvailable: true,
        repo,
      }),
    );
    try {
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
      expect(await screen.findByText('2222222')).toBeTruthy();
      expect(getSpy).toHaveBeenCalledTimes(1);
    } finally {
      if (originalGet) getSpy.mockImplementation(originalGet);
    }
  });

  it('selects the installed build by default', () => {
    const installedBuild = {
      commit: '1111111',
      sourceCommit: '1111111',
      version: '3.12.0',
      archive: 'updates/x-ui-linux-amd64.gz',
      sha256: 'b'.repeat(64),
    };
    const latestBuild = {
      commit: '2222222',
      sourceCommit: '2222222',
      version: '3.12.0',
      archive: 'updates/x-ui-linux-amd64.gz',
      sha256: 'c'.repeat(64),
    };
    renderWithProviders(
      <PanelUpdateModal
        open
        info={{
          currentVersion: '3.12.0',
          latestVersion: '3.12.0',
          updateAvailable: true,
          repo: {
            ...repo,
            currentCommit: '1111111',
            builds: [latestBuild, installedBuild],
            latest: latestBuild,
          },
        }}
        onClose={vi.fn()}
        onBusy={vi.fn()}
      />,
    );

    const radios = screen.getAllByRole('radio') as HTMLInputElement[];
    expect(radios[0]?.checked).toBe(false);
    expect(radios[1]?.checked).toBe(true);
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

  it('reloads when the update response is lost but the status succeeds', async () => {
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

    const reload = vi.fn();
    const originalLocation = window.location;
    Object.defineProperty(window, 'location', {
      configurable: true,
      value: { ...originalLocation, reload },
    });
    const getSpy = vi.mocked(HttpUtil.get);
    const originalGet = getSpy.getMockImplementation();
    getSpy
      .mockResolvedValueOnce(new Msg(true, '', { runId: 'old', state: 'success' }))
      .mockResolvedValue(new Msg(true, '', { runId: 'new', state: 'success' }));
    vi.mocked(HttpUtil.post).mockResolvedValue({
      success: false,
      msg: 'Failed to fetch',
    } as unknown as Msg<unknown>);
    const sleep = vi.spyOn(PromiseUtil, 'sleep').mockResolvedValue(undefined);

    try {
      renderWithProviders(
        <PanelUpdateModal
          open
          info={{
            currentVersion: '3.12.0',
            latestVersion: '3.13.0',
            updateAvailable: true,
            repo,
          }}
          onClose={vi.fn()}
          onBusy={vi.fn()}
        />,
      );
      fireEvent.click(screen.getByRole('button', { name: /Update to latest/ }));
      const config = confirm.mock.calls[0]?.[0];
      if (!config?.onOk) throw new Error('Confirmation onOk handler was not registered');
      config.onOk();
      await vi.waitFor(() => expect(reload).toHaveBeenCalledOnce());
      expect(getSpy).toHaveBeenCalledTimes(2);
    } finally {
      Object.defineProperty(window, 'location', {
        configurable: true,
        value: originalLocation,
      });
      if (originalGet) getSpy.mockImplementation(originalGet);
      sleep.mockRestore();
    }
  });

  it('closes the confirmation before the repo update request finishes', async () => {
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
    await vi.waitFor(() =>
      expect(HttpUtil.post).toHaveBeenCalledWith(
        '/panel/api/server/updatePanel',
        {
          branch: 'feat/v2-3.12.0',
          commit: '2222222',
        },
        { silent: true },
      ),
    );
    expect(onBusy).toHaveBeenCalledWith({
      busy: true,
      tip: 'Installation is in progress, please do not refresh this page',
    });
  });
});
