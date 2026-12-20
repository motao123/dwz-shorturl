<script setup lang="ts">
// 条件重定向规则弹窗（v1.16）：设备 / 语言 / 国家·地区 / IP 网段 / 查询参数
// 条件 + 单一跳转或 A/B 权重分流。整组规则一次性保存（PUT 全量替换），
// 后端负责校验（含目标地址 SSRF 检查）并在保存后立即失效跳转缓存。
import { computed, ref, watch } from 'vue'
import { ElMessage } from 'element-plus/es/components/message/index'
import { Delete, Plus } from '@element-plus/icons-vue'
import {
  listShortUrlRules,
  saveShortUrlRules,
  type LinkRule,
  type LinkRuleQueryCond,
  type ShortUrl
} from '@/api/short-urls'

const props = defineProps<{
  modelValue: boolean
  link: ShortUrl | null
}>()

const emit = defineEmits<{
  'update:modelValue': [value: boolean]
  saved: []
}>()

const visible = computed({
  get: () => props.modelValue,
  set: (v: boolean) => emit('update:modelValue', v)
})

const MAX_RULES = 20

const loading = ref(false)
const saving = ref(false)
const rules = ref<LinkRule[]>([])

const linkUid = computed(() => props.link?.uid ?? '')
const dialogTitle = computed(() =>
  linkUid.value ? `条件跳转规则 · ${linkUid.value}` : '条件跳转规则'
)

const DEVICE_OPTIONS = [
  { value: 'desktop', label: '桌面设备' },
  { value: 'mobile', label: '手机' },
  { value: 'tablet', label: '平板' }
]

const LANGUAGE_OPTIONS = [
  { value: 'zh', label: '中文 (zh)' },
  { value: 'en', label: 'English (en)' },
  { value: 'ja', label: '日本語 (ja)' },
  { value: 'ko', label: '한국어 (ko)' },
  { value: 'zh-cn', label: '简体中文 (zh-CN)' },
  { value: 'zh-tw', label: '繁體中文 (zh-TW)' }
]

const COUNTRY_OPTIONS = [
  { value: 'CN', label: '中国 (CN)' },
  { value: 'HK', label: '中国香港 (HK)' },
  { value: 'MO', label: '中国澳门 (MO)' },
  { value: 'TW', label: '中国台湾 (TW)' },
  { value: 'US', label: '美国 (US)' },
  { value: 'JP', label: '日本 (JP)' },
  { value: 'KR', label: '韩国 (KR)' },
  { value: 'SG', label: '新加坡 (SG)' },
  { value: 'GB', label: '英国 (GB)' },
  { value: 'DE', label: '德国 (DE)' },
  { value: 'FR', label: '法国 (FR)' }
]

const QUERY_OP_OPTIONS = [
  { value: 'eq', label: '等于' },
  { value: 'ne', label: '不等于' },
  { value: 'contains', label: '包含' },
  { value: 'present', label: '存在' },
  { value: 'absent', label: '不存在' }
]

/** 归一化服务端返回的规则，补齐表单需要的数组与缺省值。 */
function normalizeRule(raw: Partial<LinkRule>): LinkRule {
  const cond = raw.conditions ?? {}
  return {
    id: raw.id,
    name: raw.name ?? '',
    priority: typeof raw.priority === 'number' ? raw.priority : 100,
    enabled: raw.enabled !== false,
    conditions: {
      devices: [...(cond.devices ?? [])],
      languages: [...(cond.languages ?? [])],
      countries: [...(cond.countries ?? [])],
      ips: [...(cond.ips ?? [])],
      query: (cond.query ?? []).map((q) => ({
        key: q.key ?? '',
        op: q.op ?? 'eq',
        value: q.value ?? ''
      }))
    },
    action: raw.action === 'ab' ? 'ab' : 'redirect',
    target_url: raw.target_url ?? '',
    targets: (raw.targets ?? []).map((t) => ({ url: t.url ?? '', weight: t.weight || 50 }))
  }
}

function newRule(): LinkRule {
  const nextPriority = rules.value.reduce((max, r) => Math.max(max, r.priority || 0), 0) + 10
  return {
    name: '',
    priority: Math.min(nextPriority, 1000),
    enabled: true,
    conditions: { devices: [], languages: [], countries: [], ips: [], query: [] },
    action: 'redirect',
    target_url: '',
    targets: []
  }
}

watch(
  () => props.modelValue,
  async (open) => {
    if (!open || !props.link) return
    loading.value = true
    try {
      const res = await listShortUrlRules(props.link.id)
      rules.value = (res.rules ?? []).map(normalizeRule)
    } catch (err) {
      ElMessage.error(err instanceof Error ? err.message : '加载条件规则失败')
      rules.value = []
    } finally {
      loading.value = false
    }
  }
)

function addRule() {
  if (rules.value.length >= MAX_RULES) {
    ElMessage.warning(`单条短链最多配置 ${MAX_RULES} 条规则`)
    return
  }
  rules.value.push(newRule())
}

function removeRule(index: number) {
  rules.value.splice(index, 1)
}

function addQuery(rule: LinkRule) {
  if (!rule.conditions.query) rule.conditions.query = []
  rule.conditions.query.push({ key: '', op: 'eq', value: '' })
}

function removeQuery(rule: LinkRule, index: number) {
  rule.conditions.query?.splice(index, 1)
}

function addTarget(rule: LinkRule) {
  if (!rule.targets) rule.targets = []
  rule.targets.push({ url: '', weight: 50 })
}

function removeTarget(rule: LinkRule, index: number) {
  rule.targets?.splice(index, 1)
}

function validate(): string | null {
  for (let i = 0; i < rules.value.length; i++) {
    const r = rules.value[i]
    const no = `第 ${i + 1} 条规则`
    if (!Number.isFinite(r.priority) || r.priority < 0 || r.priority > 1000) {
      return `${no}：优先级需在 0-1000 之间`
    }
    if (r.action === 'redirect') {
      if (!r.target_url.trim()) return `${no}：请填写跳转目标地址`
    } else {
      const targets = r.targets ?? []
      if (!targets.length) return `${no}：A/B 分流至少需要一个目标地址`
      for (const t of targets) {
        if (!t.url.trim()) return `${no}：A/B 分流的目标地址不能为空`
        if (!Number.isFinite(t.weight) || t.weight <= 0) return `${no}：A/B 分流权重需大于 0`
      }
    }
    for (const q of r.conditions.query ?? []) {
      if (!q.key.trim()) return `${no}：查询参数名不能为空`
    }
  }
  return null
}

function buildPayload(): LinkRule[] {
  return rules.value.map((r) => ({
    name: (r.name ?? '').trim(),
    priority: r.priority,
    enabled: r.enabled,
    conditions: {
      devices: r.conditions.devices ?? [],
      languages: r.conditions.languages ?? [],
      countries: r.conditions.countries ?? [],
      ips: r.conditions.ips ?? [],
      query: (r.conditions.query ?? []).map((q: LinkRuleQueryCond) => ({
        key: q.key.trim(),
        op: q.op,
        value: q.op === 'present' || q.op === 'absent' ? '' : q.value ?? ''
      }))
    },
    action: r.action,
    target_url: r.action === 'redirect' ? r.target_url.trim() : '',
    targets: r.action === 'ab' ? (r.targets ?? []).map((t) => ({ url: t.url.trim(), weight: t.weight })) : []
  }))
}

async function save() {
  if (!props.link) return
  const err = validate()
  if (err) {
    ElMessage.warning(err)
    return
  }
  saving.value = true
  try {
    const res = await saveShortUrlRules(props.link.id, buildPayload())
    const count = res.rules?.length ?? 0
    ElMessage.success(count > 0 ? `已保存 ${count} 条条件跳转规则` : '已清空条件跳转规则')
    emit('saved')
    visible.value = false
  } catch (e) {
    ElMessage.error(e instanceof Error ? e.message : '保存规则失败')
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <el-dialog
    v-model="visible"
    :title="dialogTitle"
    width="840px"
    top="5vh"
    :close-on-click-modal="false"
    class="rules-dialog"
    data-testid="link-rules-dialog"
  >
    <div v-loading="loading" class="rules-body">
      <div class="rules-hint">
        按优先级数字从小到大依次匹配（数字越小越先）；每条规则的多个条件需同时满足（AND），
        未配置任何条件的规则会匹配所有访客。全部未命中时跳转默认长链。
      </div>

      <el-empty
        v-if="!loading && !rules.length"
        :image-size="72"
        description="暂无规则，点击下方「添加规则」配置条件跳转或 A/B 分流"
      />

      <div v-for="(rule, ri) in rules" :key="ri" class="rule-card" :data-testid="`rule-card-${ri}`">
        <div class="rule-head">
          <span class="rule-index">规则 {{ ri + 1 }}</span>
          <el-input
            v-model="rule.name"
            placeholder="规则名称（可选，如：移动端 / 微信渠道）"
            maxlength="100"
            class="rule-name"
            :data-testid="`rule-name-${ri}`"
          />
          <span class="rule-priority">
            <span class="rule-label">优先级</span>
            <el-input-number
              v-model="rule.priority"
              :min="0"
              :max="1000"
              :step="10"
              size="small"
              controls-position="right"
              class="priority-input"
              :data-testid="`rule-priority-${ri}`"
            />
          </span>
          <el-switch
            v-model="rule.enabled"
            inline-prompt
            active-text="启用"
            inactive-text="停用"
            :data-testid="`rule-enabled-${ri}`"
          />
          <el-button
            link
            type="danger"
            :icon="Delete"
            :aria-label="`删除规则 ${ri + 1}`"
            :data-testid="`rule-remove-${ri}`"
            @click="removeRule(ri)"
          >
            删除
          </el-button>
        </div>

        <div class="rule-section">
          <div class="rule-section-title">匹配条件（全部满足才命中；留空表示不限制）</div>
          <div class="cond-grid">
            <div class="cond-item">
              <span class="cond-label">设备</span>
              <el-select
                v-model="rule.conditions.devices"
                multiple
                collapse-tags
                collapse-tags-tooltip
                placeholder="不限设备"
                :data-testid="`rule-devices-${ri}`"
              >
                <el-option v-for="d in DEVICE_OPTIONS" :key="d.value" :label="d.label" :value="d.value" />
              </el-select>
            </div>
            <div class="cond-item">
              <span class="cond-label">语言</span>
              <el-select
                v-model="rule.conditions.languages"
                multiple
                filterable
                allow-create
                default-first-option
                collapse-tags
                collapse-tags-tooltip
                placeholder="不限语言（输入后回车，如 zh、en）"
                :data-testid="`rule-languages-${ri}`"
              >
                <el-option v-for="l in LANGUAGE_OPTIONS" :key="l.value" :label="l.label" :value="l.value" />
              </el-select>
            </div>
            <div class="cond-item">
              <span class="cond-label">国家 / 地区</span>
              <el-select
                v-model="rule.conditions.countries"
                multiple
                filterable
                allow-create
                default-first-option
                collapse-tags
                collapse-tags-tooltip
                placeholder="不限国家（两位代码，如 CN、US）"
                :data-testid="`rule-countries-${ri}`"
              >
                <el-option v-for="c in COUNTRY_OPTIONS" :key="c.value" :label="c.label" :value="c.value" />
              </el-select>
            </div>
            <div class="cond-item">
              <span class="cond-label">访客 IP / 网段</span>
              <el-select
                v-model="rule.conditions.ips"
                multiple
                filterable
                allow-create
                default-first-option
                collapse-tags
                collapse-tags-tooltip
                placeholder="不限 IP（如 1.2.3.4 或 10.0.0.0/8）"
                :data-testid="`rule-ips-${ri}`"
              >
                <el-option v-for="ip in rule.conditions.ips" :key="ip" :label="ip" :value="ip" />
              </el-select>
            </div>
          </div>

          <div class="query-block">
            <div class="query-head">
              <span class="cond-label">查询参数</span>
              <el-button
                link
                type="primary"
                size="small"
                :data-testid="`rule-add-query-${ri}`"
                @click="addQuery(rule)"
              >
                + 添加参数条件
              </el-button>
            </div>
            <div v-if="!rule.conditions.query?.length" class="query-empty">未设置查询参数条件</div>
            <div
              v-for="(q, qi) in rule.conditions.query"
              :key="qi"
              class="query-row"
            >
              <el-input
                v-model="q.key"
                placeholder="参数名，如 utm_source"
                class="query-key"
                :data-testid="`rule-query-key-${ri}-${qi}`"
              />
              <el-select v-model="q.op" class="query-op" :data-testid="`rule-query-op-${ri}-${qi}`">
                <el-option v-for="op in QUERY_OP_OPTIONS" :key="op.value" :label="op.label" :value="op.value" />
              </el-select>
              <el-input
                v-model="q.value"
                :disabled="q.op === 'present' || q.op === 'absent'"
                placeholder="匹配值"
                class="query-val"
                :data-testid="`rule-query-value-${ri}-${qi}`"
              />
              <el-button
                link
                type="danger"
                :icon="Delete"
                aria-label="删除参数条件"
                @click="removeQuery(rule, qi)"
              />
            </div>
          </div>
        </div>

        <div class="rule-section">
          <div class="rule-section-title">命中后动作</div>
          <el-radio-group v-model="rule.action" :data-testid="`rule-action-${ri}`">
            <el-radio-button value="redirect">跳转到指定地址</el-radio-button>
            <el-radio-button value="ab">A/B 权重分流</el-radio-button>
          </el-radio-group>

          <div v-if="rule.action === 'redirect'" class="action-body">
            <el-input
              v-model="rule.target_url"
              placeholder="https://example.com/landing"
              :data-testid="`rule-target-${ri}`"
            />
          </div>
          <div v-else class="action-body">
            <div v-for="(t, ti) in rule.targets" :key="ti" class="target-row">
              <el-input
                v-model="t.url"
                placeholder="https://example.com/page-a"
                class="target-url"
                :data-testid="`rule-ab-url-${ri}-${ti}`"
              />
              <el-input-number
                v-model="t.weight"
                :min="1"
                :max="1000"
                controls-position="right"
                class="target-weight"
                :data-testid="`rule-ab-weight-${ri}-${ti}`"
              />
              <span class="target-unit">权重</span>
              <el-button
                link
                type="danger"
                :icon="Delete"
                aria-label="删除分流目标"
                @click="removeTarget(rule, ti)"
              />
            </div>
            <div class="target-foot">
              <el-button
                link
                type="primary"
                size="small"
                :data-testid="`rule-add-target-${ri}`"
                @click="addTarget(rule)"
              >
                + 添加分流目标
              </el-button>
              <span class="ab-tip">同一访客同一短链会稳定命中同一目标（按访客 IP 计算）</span>
            </div>
          </div>
        </div>
      </div>

      <el-button
        class="add-rule-btn"
        :icon="Plus"
        :disabled="rules.length >= MAX_RULES"
        data-testid="rule-add"
        @click="addRule"
      >
        添加规则
      </el-button>
    </div>

    <template #footer>
      <span class="footer-count">共 {{ rules.length }} / {{ MAX_RULES }} 条规则</span>
      <el-button @click="visible = false">取消</el-button>
      <el-button type="primary" :loading="saving" data-testid="rules-save" @click="save">
        保存规则
      </el-button>
    </template>
  </el-dialog>
</template>

<style scoped>
.rules-body {
  max-height: 68vh;
  overflow-y: auto;
  padding-right: 4px;
}

.rules-hint {
  padding: 10px 12px;
  margin-bottom: 12px;
  font-size: 12.5px;
  line-height: 1.6;
  color: var(--el-text-color-secondary);
  background: var(--el-fill-color-light);
  border-radius: 8px;
}

.rule-card {
  padding: 14px;
  margin-bottom: 14px;
  border: 1px solid var(--el-border-color-lighter);
  border-radius: 10px;
  background: var(--el-bg-color);
}

.rule-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 10px;
  margin-bottom: 10px;
}

.rule-index {
  font-size: 13px;
  font-weight: 700;
  color: var(--el-color-primary);
  white-space: nowrap;
}

.rule-name {
  flex: 1 1 200px;
  min-width: 160px;
}

.rule-priority {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  white-space: nowrap;
}

.rule-label {
  font-size: 12.5px;
  color: var(--el-text-color-secondary);
}

.priority-input {
  width: 104px;
}

.rule-section {
  padding-top: 10px;
  margin-top: 10px;
  border-top: 1px dashed var(--el-border-color-lighter);
}

.rule-section-title {
  margin-bottom: 8px;
  font-size: 12.5px;
  font-weight: 600;
  color: var(--el-text-color-regular);
}

.cond-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 10px 14px;
}

.cond-item {
  display: flex;
  flex-direction: column;
  gap: 4px;
  min-width: 0;
}

.cond-label {
  font-size: 12px;
  color: var(--el-text-color-secondary);
}

.query-block {
  margin-top: 12px;
}

.query-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin-bottom: 6px;
}

.query-empty {
  font-size: 12px;
  color: var(--el-text-color-placeholder);
}

.query-row {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-bottom: 6px;
}

.query-key {
  flex: 1 1 150px;
}

.query-op {
  flex: 0 0 104px;
  width: 104px;
}

.query-val {
  flex: 1 1 130px;
}

.action-body {
  margin-top: 10px;
}

.target-row {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-bottom: 8px;
}

.target-url {
  flex: 1 1 auto;
}

.target-weight {
  width: 104px;
  flex: 0 0 104px;
}

.target-unit {
  font-size: 12px;
  color: var(--el-text-color-secondary);
  white-space: nowrap;
}

.target-foot {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 10px;
}

.ab-tip {
  font-size: 12px;
  color: var(--el-text-color-placeholder);
}

.add-rule-btn {
  width: 100%;
  border-style: dashed;
}

.footer-count {
  float: left;
  font-size: 12.5px;
  line-height: 32px;
  color: var(--el-text-color-secondary);
}

@media (max-width: 720px) {
  .cond-grid {
    grid-template-columns: 1fr;
  }
  .query-row,
  .target-row {
    flex-wrap: wrap;
  }
}
</style>
