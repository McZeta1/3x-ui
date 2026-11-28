import { useCallback, useEffect, useMemo, useState } from 'react';
import {
  Alert,
  Button,
  Checkbox,
  Form,
  Input,
  InputNumber,
  Modal,
  Popconfirm,
  Space,
  Switch,
  Table,
  Tag,
  Tooltip,
  Typography,
  message,
} from 'antd';
import {
  DeleteOutlined,
  EyeOutlined,
  PlusOutlined,
  ReloadOutlined,
  SaveOutlined,
  WarningOutlined,
} from '@ant-design/icons';
import { HttpUtil } from '@/utils';

interface HappProfileInfo {
  id: string;
  remarks: string;
  outboundCount: number;
}

interface HappProfileSource {
  id: number;
  remark: string;
  url: string;
  userAgent: string;
  xHwid: string;
  enabled: boolean;
  allowPrivate: boolean;
  allowInsecure: boolean;
  updateInterval: number;
  selectedProfileIds: string[];
  profiles: HappProfileInfo[];
  lastUpdated: number;
  lastError: string;
}

interface HappProfilesManagerProps {
  open: boolean;
  onClose: () => void;
}

// HttpUtil sends form-urlencoded by default.
// Happ profile API handlers use Gin ShouldBindJSON, so these requests
// must explicitly declare application/json.
const JSON_POST_OPTIONS = {
  silent: true,
  headers: {
    'Content-Type': 'application/json',
  },
};

function ProfileSelection({
  source,
  onSave,
}: {
  source: HappProfileSource;
  onSave: (id: number, profileIds: string[]) => Promise<void>;
}) {
  const [selected, setSelected] = useState<string[]>(source.selectedProfileIds || []);
  const [saving, setSaving] = useState(false);

  useEffect(() => {
    setSelected(source.selectedProfileIds || []);
  }, [source.selectedProfileIds]);

  async function save() {
    setSaving(true);
    try {
      await onSave(source.id, selected);
    } finally {
      setSaving(false);
    }
  }

  return (
    <Space direction="vertical" style={{ width: '100%' }} size="small">
      <Space wrap>
        <Tag color="blue">Selected: {selected.length}/{source.profiles.length}</Tag>
        <Button size="small" onClick={() => setSelected(source.profiles.map((p) => p.id))}>
          Select all
        </Button>
        <Button size="small" onClick={() => setSelected([])}>
          Clear
        </Button>
        <Button
          size="small"
          type="primary"
          icon={<SaveOutlined aria-hidden />}
          loading={saving}
          onClick={save}
        >
          Save selection
        </Button>
      </Space>

      <div
        style={{
          display: 'grid',
          gridTemplateColumns: 'repeat(auto-fit, minmax(260px, 1fr))',
          gap: 8,
        }}
      >
        {source.profiles.map((profile) => (
          <Checkbox
            key={profile.id}
            checked={selected.includes(profile.id)}
            onChange={(event) => {
              setSelected((current) =>
                event.target.checked
                  ? [...current, profile.id]
                  : current.filter((id) => id !== profile.id),
              );
            }}
          >
            <span>{profile.remarks}</span>
            <Typography.Text type="secondary" style={{ marginLeft: 6 }}>
              ({profile.outboundCount} outbounds)
            </Typography.Text>
          </Checkbox>
        ))}
      </div>
    </Space>
  );
}

export default function HappProfilesManager({ open, onClose }: HappProfilesManagerProps) {
  const [messageApi, messageContextHolder] = message.useMessage();
  const [sources, setSources] = useState<HappProfileSource[]>([]);
  const [loading, setLoading] = useState(false);
  const [previewing, setPreviewing] = useState(false);
  const [creating, setCreating] = useState(false);
  const [busyId, setBusyId] = useState<number | null>(null);
  const [previewProfiles, setPreviewProfiles] = useState<HappProfileInfo[]>([]);
  const [selectedPreviewIds, setSelectedPreviewIds] = useState<string[]>([]);
  const [remark, setRemark] = useState('');
  const [url, setUrl] = useState('');
  const [userAgent, setUserAgent] = useState('');
  const [xHwid, setXHwid] = useState('');
  const [updateInterval, setUpdateInterval] = useState(3600);
  const [allowPrivate, setAllowPrivate] = useState(false);
  const [allowInsecure, setAllowInsecure] = useState(false);

  const sourceCount = useMemo(() => sources.length, [sources.length]);

  const loadSources = useCallback(async () => {
    setLoading(true);
    try {
      const response = await HttpUtil.get<HappProfileSource[]>(
        '/panel/api/xray/happ-profiles',
        undefined,
        { silent: true },
      );

      if (response?.success) {
        setSources(Array.isArray(response.obj) ? response.obj : []);
      } else {
        messageApi.error(response?.msg || 'Failed to load Happ JSON sources');
      }
    } catch {
      messageApi.error('Failed to load Happ JSON sources');
    } finally {
      setLoading(false);
    }
  }, [messageApi]);

  useEffect(() => {
    if (open) void loadSources();
  }, [open, loadSources]);

  function previewBody() {
    return { url, userAgent, xHwid, allowPrivate, allowInsecure };
  }

  async function preview() {
    if (!url.trim()) {
      messageApi.warning('Enter the JSON subscription URL first');
      return;
    }

    setPreviewing(true);
    setPreviewProfiles([]);
    setSelectedPreviewIds([]);

    try {
      const response = await HttpUtil.post<HappProfileInfo[]>(
        '/panel/api/xray/happ-profiles/preview',
        previewBody(),
        JSON_POST_OPTIONS,
      );

      if (response?.success && Array.isArray(response.obj)) {
        setPreviewProfiles(response.obj);
        messageApi.success(`Found ${response.obj.length} profiles`);
      } else {
        messageApi.error(response?.msg || 'The source did not return valid Xray JSON profiles');
      }
    } catch {
      messageApi.error('Failed to preview Happ JSON source');
    } finally {
      setPreviewing(false);
    }
  }

  async function createSource() {
    if (!remark.trim() || !url.trim()) {
      messageApi.warning('Provider name and URL are required');
      return;
    }

    if (previewProfiles.length === 0) {
      messageApi.warning('Preview the source and select the profiles first');
      return;
    }

    setCreating(true);

    try {
      const response = await HttpUtil.post<HappProfileSource>(
        '/panel/api/xray/happ-profiles',
        {
          remark,
          url,
          userAgent,
          xHwid,
          allowPrivate,
          allowInsecure,
          enabled: true,
          updateInterval,
          selectedProfileIds: selectedPreviewIds,
        },
        JSON_POST_OPTIONS,
      );

      if (response?.success) {
        messageApi.success('Happ JSON source added');
        setRemark('');
        setUrl('');
        setUserAgent('');
        setXHwid('');
        setPreviewProfiles([]);
        setSelectedPreviewIds([]);
        await loadSources();
      } else {
        messageApi.error(response?.msg || 'Failed to add Happ JSON source');
      }
    } catch {
      messageApi.error('Failed to add Happ JSON source');
    } finally {
      setCreating(false);
    }
  }

  async function saveSelection(id: number, selectedProfileIds: string[]) {
    const response = await HttpUtil.post<unknown>(
      `/panel/api/xray/happ-profiles/${id}/selection`,
      { selectedProfileIds },
      JSON_POST_OPTIONS,
    );

    if (!response?.success) {
      messageApi.error(response?.msg || 'Failed to save profile selection');
      return;
    }

    messageApi.success('Profile selection saved');
    await loadSources();
  }

  async function toggleSource(source: HappProfileSource, enabled: boolean) {
    setBusyId(source.id);

    try {
      const response = await HttpUtil.post<unknown>(
        `/panel/api/xray/happ-profiles/${source.id}/enabled`,
        { enabled },
        JSON_POST_OPTIONS,
      );

      if (response?.success) {
        await loadSources();
      } else {
        messageApi.error(response?.msg || 'Failed to update source');
      }
    } catch {
      messageApi.error('Failed to update source');
    } finally {
      setBusyId(null);
    }
  }

  async function refreshSource(id: number) {
    setBusyId(id);

    try {
      const response = await HttpUtil.post<HappProfileInfo[]>(
        `/panel/api/xray/happ-profiles/${id}/refresh`,
        undefined,
        { silent: true },
      );

      if (response?.success) {
        messageApi.success('Source refreshed');
        await loadSources();
      } else {
        messageApi.error(response?.msg || 'Failed to refresh source');
      }
    } catch {
      messageApi.error('Failed to refresh source');
    } finally {
      setBusyId(null);
    }
  }

  async function deleteSource(id: number) {
    setBusyId(id);

    try {
      const response = await HttpUtil.post<unknown>(
        `/panel/api/xray/happ-profiles/${id}/del`,
        undefined,
        { silent: true },
      );

      if (response?.success) {
        messageApi.success('Source deleted');
        await loadSources();
      } else {
        messageApi.error(response?.msg || 'Failed to delete source');
      }
    } catch {
      messageApi.error('Failed to delete source');
    } finally {
      setBusyId(null);
    }
  }

  return (
    <>
      {messageContextHolder}

      <Modal
        title="Happ JSON profiles"
        open={open}
        onCancel={onClose}
        footer={null}
        width={960}
        destroyOnHidden
      >
        <Space direction="vertical" size="large" style={{ width: '100%' }}>
          <Alert
            type="info"
            showIcon
            message="Import complete Xray profiles"
            description="Enter the provider URL and, when required, the same User-Agent and X-HWID that the Happ client sends. Preview profiles downloads the provider JSON and lists available profiles; it does not save the source. Select profiles, then click Save subscription. The Save subscription button stays visible but is enabled only after a successful preview and profile selection. Reload only rereads sources already saved in this panel; the refresh icon on a source fetches its JSON from the provider again."
          />

          <Form layout="vertical" size="small">
            <Form.Item label="Provider name" required>
              <Input value={remark} onChange={(event) => setRemark(event.target.value)} />
            </Form.Item>

            <Form.Item label="JSON URL" required>
              <Input value={url} onChange={(event) => setUrl(event.target.value)} />
            </Form.Item>

            <Form.Item label="User-Agent">
              <Input
                value={userAgent}
                onChange={(event) => setUserAgent(event.target.value)}
                placeholder="For example: Happ/4.8.0/Android/..."
                maxLength={512}
              />
            </Form.Item>

            <Form.Item label="X-HWID">
              <Input
                value={xHwid}
                onChange={(event) => setXHwid(event.target.value)}
                placeholder="Copy the x-hwid value sent by your Happ client"
                maxLength={512}
                autoComplete="off"
              />
            </Form.Item>

            <Form.Item label="Refresh interval (seconds)">
              <InputNumber
                min={60}
                max={604800}
                value={updateInterval}
                onChange={(value) => setUpdateInterval(Number(value) || 3600)}
                style={{ width: 180 }}
              />
            </Form.Item>

            <Space wrap>
              <Tooltip title="Allow fetching from private/internal IP addresses. Enable only for a trusted provider URL.">
                <Checkbox
                  checked={allowPrivate}
                  onChange={(event) => setAllowPrivate(event.target.checked)}
                >
                  Allow private IP
                </Checkbox>
              </Tooltip>

              <Tooltip title="Disable TLS certificate verification. Use only if the trusted provider has a broken certificate.">
                <Checkbox
                  checked={allowInsecure}
                  onChange={(event) => setAllowInsecure(event.target.checked)}
                >
                  Allow insecure TLS
                </Checkbox>
              </Tooltip>

              <Tooltip title="Fetch the provider JSON and display available profiles. This does not save the subscription.">
                <Button
                  icon={<EyeOutlined aria-hidden />}
                  loading={previewing}
                  onClick={preview}
                >
                  Preview profiles
                </Button>
              </Tooltip>
            </Space>
          </Form>

          {previewProfiles.length > 0 && (
            <div>
              <Space style={{ marginBottom: 8 }} wrap>
                <Typography.Text strong>
                  Preview: {previewProfiles.length} profiles
                </Typography.Text>

                <Button
                  size="small"
                  onClick={() => setSelectedPreviewIds(previewProfiles.map((p) => p.id))}
                >
                  Select all
                </Button>

                <Button size="small" onClick={() => setSelectedPreviewIds([])}>
                  Clear
                </Button>

                <Tag color="blue">Selected {selectedPreviewIds.length}</Tag>
              </Space>

              <div
                style={{
                  maxHeight: 240,
                  overflow: 'auto',
                  display: 'grid',
                  gap: 6,
                }}
              >
                {previewProfiles.map((profile) => (
                  <Checkbox
                    key={profile.id}
                    checked={selectedPreviewIds.includes(profile.id)}
                    onChange={(event) =>
                      setSelectedPreviewIds((current) =>
                        event.target.checked
                          ? [...current, profile.id]
                          : current.filter((id) => id !== profile.id),
                      )
                    }
                  >
                    {profile.remarks}{' '}
                    <Typography.Text type="secondary">
                      ({profile.outboundCount} outbounds)
                    </Typography.Text>
                  </Checkbox>
                ))}
              </div>
            </div>
          )}

          <Space wrap>
            <Button
              type="primary"
              icon={<PlusOutlined aria-hidden />}
              loading={creating}
              disabled={previewing || previewProfiles.length === 0 || selectedPreviewIds.length === 0}
              onClick={createSource}
            >
              Save subscription
            </Button>
            {previewProfiles.length === 0 && (
              <Typography.Text type="secondary">
                Preview profiles and select at least one profile to enable saving.
              </Typography.Text>
            )}
          </Space>

          <div>
            <Space style={{ marginBottom: 8 }}>
              <Typography.Text strong>
                Configured sources ({sourceCount})
              </Typography.Text>

              <Tooltip title="Reload the list of sources already saved in this panel. It does not contact the provider.">
                <Button
                  size="small"
                  icon={<ReloadOutlined aria-hidden />}
                  loading={loading}
                  onClick={loadSources}
                >
                  Reload
                </Button>
              </Tooltip>
            </Space>

            <Table<HappProfileSource>
              size="small"
              rowKey="id"
              loading={loading}
              dataSource={sources}
              pagination={false}
              expandable={{
                expandedRowRender: (source) => (
                  <ProfileSelection source={source} onSave={saveSelection} />
                ),
                rowExpandable: (source) => source.profiles.length > 0,
              }}
              columns={[
                {
                  title: 'Provider',
                  dataIndex: 'remark',
                  render: (_: unknown, source) => (
                    <div>
                      <div>{source.remark}</div>
                      <Typography.Text
                        type="secondary"
                        style={{ fontSize: 11, wordBreak: 'break-all' }}
                      >
                        {source.url}
                      </Typography.Text>
                    </div>
                  ),
                },
                {
                  title: 'Profiles',
                  align: 'center',
                  render: (_: unknown, source) =>
                    `${source.selectedProfileIds.length}/${source.profiles.length}`,
                },
                {
                  title: 'Last update',
                  dataIndex: 'lastUpdated',
                  render: (value: number) =>
                    value ? new Date(value * 1000).toLocaleString() : 'Never',
                },
                {
                  title: 'Enabled',
                  dataIndex: 'enabled',
                  render: (enabled: boolean, source) => (
                    <Switch
                      size="small"
                      checked={enabled}
                      loading={busyId === source.id}
                      onChange={(value) => toggleSource(source, value)}
                    />
                  ),
                },
                {
                  title: 'Actions',
                  render: (_: unknown, source) => (
                    <Space size="small">
                      <Tooltip
                        title={
                          source.lastError
                            ? `Last error: ${source.lastError}. Click to retry fetching the provider JSON.`
                            : 'Fetch the latest JSON from the provider and update the saved profiles.'
                        }
                      >
                        <Button
                          size="small"
                          icon={
                            source.lastError ? (
                              <WarningOutlined aria-hidden />
                            ) : (
                              <ReloadOutlined aria-hidden />
                            )
                          }
                          loading={busyId === source.id}
                          onClick={() => refreshSource(source.id)}
                        />
                      </Tooltip>

                      <Popconfirm
                        title="Delete this source?"
                        onConfirm={() => deleteSource(source.id)}
                        okText="Delete"
                        cancelText="Cancel"
                      >
                        <Button
                          size="small"
                          danger
                          icon={<DeleteOutlined aria-hidden />}
                          loading={busyId === source.id}
                        />
                      </Popconfirm>
                    </Space>
                  ),
                },
              ]}
            />
          </div>
        </Space>
      </Modal>
    </>
  );
}