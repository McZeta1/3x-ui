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
  Select,
  Space,
  Spin,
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
  ProfileOutlined,
  ReloadOutlined,
  SaveOutlined,
  ThunderboltOutlined,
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
  whitelistProfileIds: string[];
  profiles: HappProfileInfo[];
  lastUpdated: number;
  lastError: string;
  lastApplied: number;
  lastApplyError: string;
  appliedOutbounds: number;
  appliedBalancers: number;
  appliedRules: number;
  appliedInbounds: number;
}

interface HappPlanSummary {
  outbounds: number;
  balancers: number;
  rules: number;
  inbounds: number;
  outboundTags: string[];
  balancerTags: string[];
  inboundTags: string[];
  warnings?: string[];
}

interface HappApplyResult {
  outbounds: number;
  balancers: number;
  rules: number;
  inbounds: number;
  deleted: number;
  changed: boolean;
  warnings?: string[];
}

interface HappProfilesManagerProps {
  open: boolean;
  onClose: () => void;
  onApplied?: () => void;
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
  onSave: (id: number, profileIds: string[], whitelistIds: string[]) => Promise<void>;
}) {
  const [selected, setSelected] = useState<string[]>(source.selectedProfileIds || []);
  const [whitelist, setWhitelist] = useState<string[]>(source.whitelistProfileIds || []);
  const [saving, setSaving] = useState(false);

  useEffect(() => {
    setSelected(source.selectedProfileIds || []);
    setWhitelist(source.whitelistProfileIds || []);
  }, [source.selectedProfileIds, source.whitelistProfileIds]);

  function groupOf(id: string): 'panel' | 'whitelist' | undefined {
    if (selected.includes(id)) return 'panel';
    if (whitelist.includes(id)) return 'whitelist';
    return undefined;
  }

  function setGroup(id: string, group: 'panel' | 'whitelist' | undefined) {
    setSelected((current) => current.filter((value) => value !== id));
    setWhitelist((current) => current.filter((value) => value !== id));
    if (group === 'panel') setSelected((current) => [...current, id]);
    if (group === 'whitelist') setWhitelist((current) => [...current, id]);
  }

  async function save() {
    setSaving(true);
    try {
      await onSave(source.id, selected, whitelist);
    } finally {
      setSaving(false);
    }
  }

  return (
    <Space direction="vertical" style={{ width: '100%' }} size="small">
      <Space wrap>
        <Tag color="blue">Panel: {selected.length}/{source.profiles.length}</Tag>
        <Tag color="gold">Whitelist: {whitelist.length}</Tag>
        <Button
          size="small"
          onClick={() => {
            setSelected(source.profiles.map((p) => p.id));
            setWhitelist([]);
          }}
        >
          All to panel
        </Button>
        <Button
          size="small"
          onClick={() => {
            setSelected([]);
            setWhitelist(source.profiles.map((p) => p.id));
          }}
        >
          All to whitelist
        </Button>
        <Button
          size="small"
          onClick={() => {
            setSelected([]);
            setWhitelist([]);
          }}
        >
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

      <div style={{ maxHeight: 360, overflow: 'auto' }}>
        {source.profiles.map((profile) => (
          <div
            key={profile.id}
            style={{
              display: 'flex',
              alignItems: 'center',
              justifyContent: 'space-between',
              gap: 12,
              padding: '4px 0',
            }}
          >
            <span>
              {profile.remarks}
              <Typography.Text type="secondary" style={{ marginLeft: 6 }}>
                ({profile.outboundCount} outbounds)
              </Typography.Text>
            </span>
            <Select
              size="small"
              style={{ width: 130 }}
              allowClear
              placeholder="Not used"
              value={groupOf(profile.id)}
              onChange={(value) => setGroup(profile.id, value)}
              options={[
                { value: 'panel', label: 'Panel' },
                { value: 'whitelist', label: 'Whitelist' },
              ]}
            />
          </div>
        ))}
      </div>
    </Space>
  );
}

function TagList({ label, values }: { label: string; values: string[] }) {
  if (values.length === 0) {
    return null;
  }

  return (
    <div>
      <Typography.Text strong>
        {label} ({values.length})
      </Typography.Text>
      <div
        style={{
          maxHeight: 160,
          overflow: 'auto',
          display: 'flex',
          flexWrap: 'wrap',
          gap: 4,
          marginTop: 4,
        }}
      >
        {values.map((value) => (
          <Tag key={value} style={{ marginInlineEnd: 0 }}>
            {value}
          </Tag>
        ))}
      </div>
    </div>
  );
}

export default function HappProfilesManager({
  open,
  onClose,
  onApplied,
}: HappProfilesManagerProps) {
  const [messageApi, messageContextHolder] = message.useMessage();
  const [sources, setSources] = useState<HappProfileSource[]>([]);
  const [loading, setLoading] = useState(false);
  const [previewing, setPreviewing] = useState(false);
  const [creating, setCreating] = useState(false);
  const [busyId, setBusyId] = useState<number | null>(null);
  const [planSource, setPlanSource] = useState<HappProfileSource | null>(null);
  const [plan, setPlan] = useState<HappPlanSummary | null>(null);
  const [planLoading, setPlanLoading] = useState(false);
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

  // Every source mutation can rewrite the panel's Xray template, so the
  // Outbounds tab must re-read it once the modal is done.
  const reloadAfterMutation = useCallback(async () => {
    await loadSources();
    onApplied?.();
  }, [loadSources, onApplied]);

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
        await reloadAfterMutation();
      } else {
        messageApi.error(response?.msg || 'Failed to add Happ JSON source');
      }
    } catch {
      messageApi.error('Failed to add Happ JSON source');
    } finally {
      setCreating(false);
    }
  }

  async function saveSelection(
    id: number,
    selectedProfileIds: string[],
    whitelistProfileIds: string[],
  ) {
    const response = await HttpUtil.post<unknown>(
      `/panel/api/xray/happ-profiles/${id}/selection`,
      { selectedProfileIds, whitelistProfileIds },
      JSON_POST_OPTIONS,
    );

    if (!response?.success) {
      messageApi.error(response?.msg || 'Failed to save profile selection');
      return;
    }

    messageApi.success('Profile selection saved');
    await reloadAfterMutation();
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
        await reloadAfterMutation();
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
        await reloadAfterMutation();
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
        await reloadAfterMutation();
      } else {
        messageApi.error(response?.msg || 'Failed to delete source');
      }
    } catch {
      messageApi.error('Failed to delete source');
    } finally {
      setBusyId(null);
    }
  }

  async function previewPlan(source: HappProfileSource) {
    setPlanSource(source);
    setPlan(null);
    setPlanLoading(true);

    try {
      const response = await HttpUtil.post<HappPlanSummary>(
        `/panel/api/xray/happ-profiles/${source.id}/plan`,
        undefined,
        { silent: true },
      );

      if (response?.success && response.obj) {
        setPlan(response.obj);
      } else {
        messageApi.error(response?.msg || 'Failed to build the apply plan');
      }
    } catch {
      messageApi.error('Failed to build the apply plan');
    } finally {
      setPlanLoading(false);
    }
  }

  async function applySource(source: HappProfileSource) {
    setBusyId(source.id);

    try {
      const response = await HttpUtil.post<HappApplyResult>(
        `/panel/api/xray/happ-profiles/${source.id}/apply`,
        undefined,
        { silent: true },
      );

      if (response?.success && response.obj) {
        const applied = response.obj;
        messageApi.success(
          applied.changed
            ? `Applied: ${applied.outbounds} outbounds, ${applied.balancers} balancers, ${applied.rules} rules, ${applied.inbounds} inbounds`
            : 'Panel already matches this source; nothing to update',
        );
        await reloadAfterMutation();
      } else {
        messageApi.error(response?.msg || 'Failed to apply Happ profiles');
      }
    } catch {
      messageApi.error('Failed to apply Happ profiles');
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
            description="Enter the provider URL and, when required, the same User-Agent and X-HWID that the Happ client sends. Preview profiles downloads the provider JSON and lists available profiles; it does not save the source. Select profiles, then click Save subscription: the selected profiles are applied to the panel immediately — their outbounds, balancers and observatory keep the profile name as a prefix, every profile also becomes one inbound with the node's protocol, transport and encryption (TLS uses the panel's own certificate and domain), and that inbound is routed to the profile's own balancer. The provider's per-domain routing rules are not copied: replicating their geosite matchers once per profile prevents Xray from starting. Every later refresh updates those entities by name and deletes only what the provider itself dropped. Profiles can also be assigned to the whitelist group: those keep their full JSON (all outbounds, balancers and routing), are not applied to the panel, and are served only to clients that select them in the Whitelist tab. Clearing the selection and saving removes every entity this source previously added. Use Preview plan to inspect the mapping before it is written."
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
                      {source.lastApplyError && (
                        <Typography.Text
                          type="danger"
                          style={{ display: 'block', fontSize: 11, wordBreak: 'break-word' }}
                        >
                          Apply failed: {source.lastApplyError}
                        </Typography.Text>
                      )}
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
                  title: 'Applied',
                  align: 'center',
                  render: (_: unknown, source) => {
                    const total =
                      source.appliedOutbounds + source.appliedBalancers + source.appliedInbounds;

                    if (total === 0) {
                      return <Typography.Text type="secondary">Not applied</Typography.Text>;
                    }

                    return (
                      <Tooltip
                        title={`${source.appliedOutbounds} outbounds · ${source.appliedBalancers} balancers · ${source.appliedRules} rules · ${source.appliedInbounds} inbounds — last applied ${new Date(source.lastApplied * 1000).toLocaleString()}`}
                      >
                        <Tag color="green">
                          {source.appliedOutbounds} out · {source.appliedBalancers} bal ·{' '}
                          {source.appliedInbounds} in
                        </Tag>
                      </Tooltip>
                    );
                  },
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
                      <Tooltip title="Preview the panel entities this source would create or update.">
                        <Button
                          size="small"
                          icon={<ProfileOutlined aria-hidden />}
                          loading={planLoading && planSource?.id === source.id}
                          onClick={() => previewPlan(source)}
                        />
                      </Tooltip>

                      <Popconfirm
                        title="Apply this source to the panel?"
                        description={`Creates or updates the entities of ${source.selectedProfileIds.length} selected profile(s) and removes what the provider dropped.`}
                        okText="Apply"
                        cancelText="Cancel"
                        onConfirm={() => applySource(source)}
                      >
                        <Button
                          size="small"
                          type="primary"
                          icon={<ThunderboltOutlined aria-hidden />}
                          loading={busyId === source.id}
                          disabled={!source.enabled || source.selectedProfileIds.length === 0}
                        />
                      </Popconfirm>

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

      <Modal
        title={planSource ? `Apply plan — ${planSource.remark}` : 'Apply plan'}
        open={planSource !== null}
        onCancel={() => {
          setPlanSource(null);
          setPlan(null);
        }}
        width={760}
        footer={[
          <Button
            key="close"
            onClick={() => {
              setPlanSource(null);
              setPlan(null);
            }}
          >
            Close
          </Button>,
          <Button
            key="apply"
            type="primary"
            icon={<ThunderboltOutlined aria-hidden />}
            disabled={!planSource?.enabled}
            onClick={() => {
              if (planSource) {
                void applySource(planSource).then(() => {
                  setPlanSource(null);
                  setPlan(null);
                });
              }
            }}
          >
            Apply now
          </Button>,
        ]}
      >
        <Space direction="vertical" size="middle" style={{ width: '100%' }}>
          {planLoading && <Spin />}

          {plan && (
            <>
              <Space wrap>
                <Tag color="blue">{plan.outbounds} outbounds</Tag>
                <Tag color="purple">{plan.balancers} balancers</Tag>
                <Tag color="cyan">{plan.rules} routing rules</Tag>
                <Tag color="green">{plan.inbounds} inbounds</Tag>
              </Space>

              {plan.warnings && plan.warnings.length > 0 && (
                <Alert
                  type="warning"
                  showIcon
                  message={`${plan.warnings.length} item(s) cannot be imported`}
                  description={
                    <div style={{ maxHeight: 140, overflow: 'auto' }}>
                      {plan.warnings.map((warning) => (
                        <div key={warning}>{warning}</div>
                      ))}
                    </div>
                  }
                />
              )}

              <TagList label="Outbounds" values={plan.outboundTags} />
              <TagList label="Balancers" values={plan.balancerTags} />
              <TagList label="Inbounds" values={plan.inboundTags} />
            </>
          )}
        </Space>
      </Modal>
    </>
  );
}