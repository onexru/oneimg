<template>
<!-- 通用表单面板：只服务「表单 + 开关」两栏的那几个页签。
     security 的 Referer 白名单已并入 SettingsSecurityPanel，seo/system 各自单列，
     这三种情况下面板不渲染，避免留下一个只有标题的空卡片。 -->
<div v-if="hasFormPanel" class="w-full">
                    <div class="surface p-3.5 sm:p-4 md:p-6">
                        <h2 class="panel-title mb-4 md:mb-5">
                            <span class="panel-icon"><i class="ri-list-settings-line"></i></span>
                            {{ activeSettingsTabLabel }}
                        </h2>

                        <div class="space-y-4 md:space-y-5">
                            <!-- ========== 上传与存储 ==========
                                 两列排布：单列时每个输入框 641px，一行一个要滚很久；
                                 路径/文件名这组都是短值，两列更紧凑。 -->
                            <div v-show="activeSettingsTab === 'storage'" class="grid gap-4 md:grid-cols-2 md:gap-5">
                                <div class="setting-group">
                                    <label class="field-label" for="default_storage">系统默认存储</label>
                                    <select id="default_storage" v-model="systemSettings.default_storage" class="input-modern" @change="handleSelectChange('default_storage', systemSettings.default_storage)">
                                        <option v-for="bucket in presetBuckets" :key="bucket.id" :value="bucket.id">{{ bucket.name }} ({{ bucket.type }})</option>
                                    </select>
                                </div>
                                <div class="setting-group">
                                    <label class="field-label" for="public_image_domain">图片直链域名</label>
                                    <input
                                        id="public_image_domain"
                                        v-model="systemSettings.public_image_domain"
                                        type="text"
                                        class="input-modern"
                                        :class="{ 'cursor-not-allowed opacity-60': publicImageDomainInputDisabled }"
                                        :disabled="publicImageDomainInputDisabled"
                                        placeholder="例如 https://img.example.com"
                                        @blur="handleFieldBlur('public_image_domain', systemSettings.public_image_domain)"
                                    />
                                    <div
                                        class="field-hint"
                                        :class="{ 'text-amber-700 dark:text-amber-300': publicImageDomainUnavailable || hasPublicImageDomain }"
                                    >
                                        {{ publicImageDomainHint }}
                                    </div>
                                </div>

                                <div class="setting-group">
                                    <label class="field-label" for="default_path">默认存储路径</label>
                                    <input id="default_path" v-model="systemSettings.default_path" type="text" class="input-modern" placeholder="/uploads/{year}/{moon}" @blur="handleFieldBlur('default_path', systemSettings.default_path)" />
                                    <div class="field-hint">魔法变量：{year} {month} {day} {hour} {minute} {random} {uuid}</div>
                                </div>

                                <div class="setting-group">
                                    <label class="field-label" for="file_name">上传文件名称</label>
                                    <input id="file_name" v-model="systemSettings.file_name" type="text" class="input-modern" placeholder="{random}" @blur="handleFieldBlur('file_name', systemSettings.file_name)" />
                                    <div class="field-hint">魔法变量：{random} {filename} {year} {month} {day} {hour} {minute} {second}</div>
                                </div>

                                <div class="setting-group">
                                    <label class="field-label" for="allowed_types">允许上传的图片类型</label>
                                    <input id="allowed_types" v-model="systemSettings.allowed_types" type="text" class="input-modern" placeholder="image/jpeg,image/png…（SVG 不允许）" @blur="handleFieldBlur('allowed_types', systemSettings.allowed_types)" />
                                    <div class="field-hint">多个 MIME 类型以英文逗号分隔</div>
                                </div>

                                <!-- 三个数值型字段：三列，窄屏堆叠 -->
                                <div class="grid gap-4 sm:grid-cols-3 md:gap-3">
                                    <div class="setting-group">
                                        <label class="field-label" for="max_file_size">最大上传大小</label>
                                        <input id="max_file_size" v-model="systemSettings.max_file_size" type="number" class="input-modern" placeholder="按字节计算" @blur="handleFieldBlur('max_file_size', systemSettings.max_file_size)" />
                                        <div class="field-hint">字节，默认 10485760</div>
                                    </div>
                                    <div v-for="field in [{ key: 'max_upload_files', label: '每批文件数' }, { key: 'tag_max_length', label: '标签字符数' }]" v-show="systemSettings[field.key] !== undefined" :key="field.key" class="setting-group">
                                        <label class="field-label" :for="field.key">{{ field.label }}</label>
                                        <input :id="field.key" v-model.number="systemSettings[field.key]" type="number" min="1" max="50" step="1" class="input-modern" @blur="handleFieldBlur(field.key, systemSettings[field.key])" />
                                    </div>
                                </div>

                                <!-- 账号默认上传配额。
                                     单独一行并说明优先级，因为「默认」和「单用户覆盖」的关系
                                     不写清楚的话，管理员会误以为这里改了对已设配额的账号也生效。 -->
                                <div class="setting-group">
                                    <label class="field-label" for="default_user_quota_gb">账号默认上传配额</label>
                                    <div class="flex items-center gap-2">
                                        <input
                                            id="default_user_quota_gb"
                                            :value="defaultQuotaGb"
                                            type="number"
                                            min="0"
                                            step="0.1"
                                            class="input-modern w-32 shrink-0"
                                            @blur="handleDefaultQuotaBlur"
                                        />
                                        <span class="text-sm text-slate-500 dark:text-slate-400">GB</span>
                                        <span class="text-xs text-slate-400 dark:text-slate-500">0 表示不限</span>
                                    </div>
                                    <div class="field-hint">
                                        未单独设置配额的账号按此额度计算；已单独设置过的账号以各自配额为准，不受这里影响。管理员不受配额限制。
                                    </div>
                                </div>
                            </div>

                            <!-- ========== 通知 ========== -->
                            <div v-show="activeSettingsTab === 'notifications'" class="grid gap-4 md:grid-cols-2 md:gap-5">
                                <div class="setting-group">
                                    <label class="field-label" for="tg_bot_token">TG Bot Token</label>
                                    <input id="tg_bot_token" v-model="systemSettings.tg_bot_token" type="text" class="input-modern" :placeholder="systemSettings.tg_bot_token_unreadable ? '原配置无法解密，请重新填写' : (systemSettings.tg_bot_token_configured ? '已配置，留空表示不修改' : '未配置，请输入 Bot Token')" @blur="handleFieldBlur('tg_bot_token', systemSettings.tg_bot_token)" />
                                    <div class="field-hint">{{ systemSettings.tg_bot_token_unreadable ? '配置密钥已变更，原值无法解密；请重新填写 Bot Token 并保存' : (systemSettings.tg_bot_token_configured ? '已配置，留空表示不修改' : '发送 Telegram 通知时必填') }}</div>
                                </div>
                                <div class="setting-group">
                                    <label class="field-label" for="tg_receivers">TG 通知接收者</label>
                                    <input id="tg_receivers" v-model="systemSettings.tg_receivers" type="text" class="input-modern" placeholder="接收通知的 TG 用户 ID" @blur="handleFieldBlur('tg_receivers', systemSettings.tg_receivers)" />
                                    <div class="field-hint">多个接收者以英文逗号分隔</div>
                                </div>
                                <div class="setting-group md:col-span-2">
                                    <label class="field-label" for="tg_notice_text">TG 通知文本</label>
                                    <input id="tg_notice_text" v-model="systemSettings.tg_notice_text" type="text" class="input-modern" placeholder="自定义 TG 通知文本" @blur="handleFieldBlur('tg_notice_text', systemSettings.tg_notice_text)" />
                                    <div class="field-hint">默认模板：{username} {date} 上传了图片 {filename}，存储容器 [{StorageType}]</div>
                                </div>
                            </div>

                            <!-- ========== 图片处理 ==========
                                 水印文本占整行（可能较长），其余四项 2×2。 -->
                            <div v-show="activeSettingsTab === 'image'" class="grid gap-4 md:grid-cols-2 md:gap-5">
                                <div class="setting-group md:col-span-2">
                                    <label class="field-label" for="watermark_text">图片水印文本</label>
                                    <input id="watermark_text" v-model="systemSettings.watermark_text" type="text" class="input-modern" :class="{ 'cursor-not-allowed opacity-60': hasPublicImageDomain }" :disabled="hasPublicImageDomain" placeholder="图片水印文本" @blur="handleFieldBlur('watermark_text', systemSettings.watermark_text)" />
                                    <div v-if="hasPublicImageDomain" class="field-hint text-amber-700 dark:text-amber-300">已配置图片直链域名，水印不会生效，请先清空直链域名再修改。</div>
                                    <div v-else class="field-hint">仅作用于新上传的图片，历史图片不会补加。</div>
                                </div>

                                <div class="setting-group">
                                    <label class="field-label" for="watermark_size">图片水印大小</label>
                                    <input id="watermark_size" v-model="systemSettings.watermark_size" type="text" class="input-modern" :class="{ 'cursor-not-allowed opacity-60': hasPublicImageDomain }" :disabled="hasPublicImageDomain" placeholder="例如 10" @blur="handleFieldBlur('watermark_size', systemSettings.watermark_size)" />
                                </div>

                                <div class="setting-group">
                                    <label class="field-label" for="watermark_color">字体颜色</label>
                                    <input id="watermark_color" v-model="systemSettings.watermark_color" type="text" class="input-modern" :class="{ 'cursor-not-allowed opacity-60': hasPublicImageDomain }" :disabled="hasPublicImageDomain" placeholder="#000000" @blur="handleFieldBlur('watermark_color', systemSettings.watermark_color)" />
                                    <div class="field-hint">十六进制色值，默认 #000000</div>
                                </div>

                                <div class="setting-group">
                                    <label class="field-label" for="watermark_opac">水印透明度</label>
                                    <input id="watermark_opac" v-model="systemSettings.watermark_opac" type="text" class="input-modern" :class="{ 'cursor-not-allowed opacity-60': hasPublicImageDomain }" :disabled="hasPublicImageDomain" placeholder="0.5" @blur="handleFieldBlur('watermark_opac', systemSettings.watermark_opac)" />
                                    <div class="field-hint">0–1 之间，默认 0.5</div>
                                </div>

                                <div class="setting-group">
                                    <label class="field-label" for="watermark_pos">水印位置</label>
                                    <select id="watermark_pos" v-model="systemSettings.watermark_pos" class="input-modern" :class="{ 'cursor-not-allowed opacity-60': hasPublicImageDomain }" :disabled="hasPublicImageDomain" @change="handleSelectChange('watermark_pos', systemSettings.watermark_pos)">
                                        <option value="" disabled>请选择位置</option>
                                        <option value="top-left">左上角</option>
                                        <option value="top-right">右上角</option>
                                        <option value="bottom-left">左下角</option>
                                        <option value="bottom-right">右下角</option>
                                        <option value="center">居中</option>
                                    </select>
                                    <div class="field-hint">系统默认右下角</div>
                                </div>
                            </div>

                            <!-- ========== 安全与登录：表单部分已并入 SettingsSecurityPanel ========== -->

                            <!-- ========== API ========== -->
                            <div v-show="activeSettingsTab === 'api'" class="setting-group">
                                <label class="field-label" for="random_image_limit">随机图最大返回数量</label>
                                <input v-if="systemSettings.random_image_limit !== undefined" id="random_image_limit" v-model.number="systemSettings.random_image_limit" type="number" min="1" max="100" step="1" class="input-modern" @blur="handleFieldBlur('random_image_limit', systemSettings.random_image_limit)" />
                                <div class="field-hint">仅 <code>model=json</code> 时生效，超出上限按上限返回。</div>
                            </div>

                            <!-- API Token：输入框与按钮分开。
                                 原布局把按钮绝对定位叠在输入框内部右侧，为此要给输入框留
                                 112px 右内边距 —— 一是凭据一长就被按钮压掉尾巴（无法读全），
                                 二是按钮高 36px 撑在 40px 输入框里，上下各差 2px，看着像错位。
                                 现在两者各自作为一个盒子并排，输入框占满剩余宽度，按钮等高于
                                 输入框，长凭据可以完整横向滚动。 -->
                            <div v-show="activeSettingsTab === 'api'" class="setting-group">
                                <div class="flex flex-wrap items-baseline justify-between gap-2">
                                    <label class="field-label !mb-0" for="api_token">API Token</label>
                                    <span v-if="systemSettings.api_token_configured" class="field-hint !mt-0">
                                        <i class="ri-shield-check-line mr-1 text-emerald-600 dark:text-emerald-400" aria-hidden="true"></i>已配置
                                    </span>
                                    <span v-else class="field-hint !mt-0">尚未配置</span>
                                </div>

                                <div class="flex flex-col gap-2 sm:flex-row sm:items-stretch">
                                    <input
                                        id="api_token"
                                        :value="generatedApiToken"
                                        readonly
                                        :type="generatedApiToken ? 'text' : 'password'"
                                        class="input-modern min-w-0 flex-1 font-mono text-xs sm:text-[13px]"
                                        :placeholder="generatedApiToken ? '' : (systemSettings.api_token_configured ? '已配置，旧凭据不可读取' : '点击右侧按钮生成')"
                                        autocomplete="off"
                                        spellcheck="false"
                                        @focus="$event.target.select()"
                                    />
                                    <!-- 窄屏堆叠时按钮撑满整行（和输入框等宽），
                                         否则 107px 的按钮挂在 336px 输入框下方，左对齐显得残缺 -->
                                    <div class="flex shrink-0 gap-2 max-sm:[&>button]:flex-1">
                                        <button
                                            v-if="generatedApiToken"
                                            type="button"
                                            class="soft-button"
                                            @click="copyApiToken"
                                        >
                                            <i :class="tokenCopied ? 'ri-check-line text-emerald-600 dark:text-emerald-400' : 'ri-file-copy-line'" aria-hidden="true"></i>
                                            <span>{{ tokenCopied ? '已复制' : '复制' }}</span>
                                        </button>
                                        <button
                                            type="button"
                                            class="primary-button"
                                            :disabled="tokenGenerating"
                                            @click="generateApiToken"
                                        >
                                            <i :class="tokenGenerating ? 'ri-loader-4-line icon-spin' : (systemSettings.api_token_configured ? 'ri-refresh-line' : 'ri-key-2-line')" aria-hidden="true"></i>
                                            <span>{{ tokenGenerating ? '生成中…' : (systemSettings.api_token_configured ? '重新生成' : '生成 Token') }}</span>
                                        </button>
                                    </div>
                                </div>
                                <div class="field-hint">凭据仅在生成后显示一次，离开本页后无法读取。重新生成会立即撤销此前凭据。请求头：<code>Authorization: oneimg_token={API Token}</code>。</div>
                            </div>

                            <!-- 有效期：与 Token 分开放，因为它是「配置」而不是「凭据」——
                                 凭据本身只显示一次，有效期却要能反复调整并在刷新后回显。
                                 已配置时多一个「应用」按钮：改有效期不必重新生成 Token，
                                 否则所有已部署的客户端都得跟着换 key。 -->
                            <div v-show="activeSettingsTab === 'api'" class="setting-group">
                                <label class="field-label" for="api_token_expiry">API 凭据有效期</label>
                                <div class="flex flex-col gap-2 sm:flex-row sm:items-center">
                                    <select id="api_token_expiry" v-model="apiTokenExpiry" class="input-modern sm:max-w-[13rem]">
                                        <option v-for="option in apiExpiryPresets" :key="option.value" :value="option.value">{{ option.label }}</option>
                                    </select>
                                    <div v-if="apiTokenExpiry === 'custom'" class="flex items-center gap-2">
                                        <input
                                            v-model.number="apiTokenCustomAmount"
                                            type="number"
                                            :min="apiTokenCustomUnit === 'm' ? 5 : 1"
                                            step="1"
                                            class="input-modern w-24"
                                            aria-label="有效期数值"
                                        />
                                        <select v-model="apiTokenCustomUnit" class="input-modern w-24" aria-label="有效期单位">
                                            <option value="d">天</option>
                                            <option value="h">小时</option>
                                            <option value="m">分钟</option>
                                        </select>
                                    </div>
                                    <button
                                        v-if="systemSettings.api_token_configured"
                                        type="button"
                                        class="soft-button shrink-0 max-sm:w-full"
                                        :disabled="apiTokenExpirySaving"
                                        @click="saveApiTokenExpiry"
                                    >
                                        <i :class="apiTokenExpirySaving ? 'ri-loader-4-line icon-spin' : 'ri-save-3-line'" aria-hidden="true"></i>
                                        <span>{{ apiTokenExpirySaving ? '保存中…' : '应用到现有凭据' }}</span>
                                    </button>
                                </div>
                                <div class="field-hint">{{ apiTokenExpiryHint }}</div>
                            </div>

                            <!-- 凭据使用信息：放在 Token 下方作为附属，而不是插在字段中间把表单割断 -->
                            <div v-show="activeSettingsTab === 'api' && Array.isArray(systemSettings.api_credentials)" class="setting-group" aria-label="API 凭据使用信息">
                                <p v-if="!systemSettings.api_credentials.length" class="field-hint !mt-0">暂无有效 API 凭据。</p>
                                <div v-for="(credential, index) in systemSettings.api_credentials" :key="index" class="rounded-[var(--radius-sm)] border border-slate-200 bg-slate-50 px-3 py-2.5 text-xs leading-5 text-slate-600 dark:border-white/10 dark:bg-slate-950 dark:text-slate-300">
                                    <p class="break-words">权限范围：{{ credential.scopes }}</p>
                                    <p>到期时间：{{ credential.never_expires ? '永久有效' : new Date(credential.expires_at).toLocaleString() }}</p>
                                    <p>最近使用：{{ credential.last_used_at ? new Date(credential.last_used_at).toLocaleString() : '尚未使用' }}</p>
                                </div>
                            </div>

                            <!-- PicGo 对接：内置兰空图床（Lsky Pro）v2 兼容接口。
                                 请求链路复用现有上传与 Token 权限，这里只展示对接参数与配置片段。 -->
                            <div v-show="activeSettingsTab === 'api'" class="setting-group">
                                <div class="flex flex-wrap items-center justify-between gap-2">
                                    <label class="field-label !mb-0">PicGo 客户端对接</label>
                                    <button type="button" class="soft-button shrink-0" @click="copyPicgoConfig">
                                        <i :class="picgoConfigCopied ? 'ri-check-line text-emerald-600 dark:text-emerald-400' : 'ri-file-copy-line'" aria-hidden="true"></i>
                                        <span>{{ picgoConfigCopied ? '已复制' : '复制 PicGo-Core 配置' }}</span>
                                    </button>
                                </div>
                                <div class="field-hint">
                                    内置兰空图床（Lsky Pro）v2 兼容上传接口，PicGo 安装 <code>web-uploader</code>（自定义 Web 图床）或 <code>lankong</code> 插件后可直接对接。
                                </div>
                                <div class="mt-2 space-y-1.5 rounded-[var(--radius-sm)] border border-slate-200 bg-slate-50 px-3 py-2.5 text-xs leading-5 text-slate-600 dark:border-white/10 dark:bg-slate-950 dark:text-slate-300">
                                    <div class="flex flex-wrap gap-x-2">
                                        <span class="shrink-0 text-slate-500 dark:text-slate-400">API 地址</span>
                                        <code class="break-all">{{ picgoUploadURL }}</code>
                                    </div>
                                    <div class="flex flex-wrap gap-x-2">
                                        <span class="shrink-0 text-slate-500 dark:text-slate-400">POST 参数名</span>
                                        <code>file</code>
                                    </div>
                                    <div class="flex flex-wrap gap-x-2">
                                        <span class="shrink-0 text-slate-500 dark:text-slate-400">JSON 路径</span>
                                        <code>data.links.url</code>
                                    </div>
                                    <div class="flex flex-wrap gap-x-2">
                                        <span class="shrink-0 text-slate-500 dark:text-slate-400">自定义请求头</span>
                                        <code class="break-all">{{ picgoHeaderJSON }}</code>
                                    </div>
                                    <div class="flex flex-wrap gap-x-2">
                                        <span class="shrink-0 text-slate-500 dark:text-slate-400">lankong 插件</span>
                                        <span>版本选 <code>V2</code>，Server 填 <code class="break-all">{{ picgoOrigin }}</code>，Auth Token 填 <code>Bearer &lt;API Token&gt;</code>；开启 Sync Delete 可同步删除图库中的图片。</span>
                                    </div>
                                </div>
                                <details class="mt-2 rounded-[var(--radius-sm)] border border-slate-200 bg-slate-50 px-3 py-2 dark:border-white/10 dark:bg-slate-950">
                                    <summary class="cursor-pointer text-xs font-medium text-slate-600 dark:text-slate-300">PicGo-Core 配置片段（~/.picgo/config.json）</summary>
                                    <pre class="mt-2 overflow-x-auto whitespace-pre text-[11px] leading-5 text-slate-600 dark:text-slate-300">{{ picgoCoreConfig }}</pre>
                                </details>
                                <div class="field-hint">
                                    {{ generatedApiToken ? '配置片段已填入刚生成的 Token，请妥善保管。' : '尚未生成 Token 时配置里以 API Token 占位，请先在上方生成并替换。' }}
                                    返回的图片链接按 APP_URL 生成绝对地址；上传仍受账号配额、存储与多存储同步设置约束。
                                </div>
                            </div>

                            <div v-show="activeSettingsTab === 'api'" class="setting-group">
                                <label class="field-label" for="random-graph-config">随机图范围</label>
                                <button id="random-graph-config" type="button" class="soft-button w-full sm:w-auto" @click="generateRandomGraph">配置随机图</button>
                                <div class="field-hint">
                                    随机图接口：<a class="font-medium text-primary underline-offset-2 hover:underline" href="/api/images/random" target="_blank" rel="noopener">/api/images/random</a>
                                </div>
                                <ul class="mt-2 space-y-1 rounded-[var(--radius-sm)] border border-slate-200 bg-slate-50 px-3 py-2.5 text-xs leading-5 text-slate-500 dark:border-white/10 dark:bg-slate-950 dark:text-slate-400">
                                    <li><code class="text-slate-700 dark:text-slate-300">tag</code> · text 标签分类</li>
                                    <li><code class="text-slate-700 dark:text-slate-300">model</code> · json / image 返回类型（数据或图片流）</li>
                                    <li><code class="text-slate-700 dark:text-slate-300">limit</code> · int 返回数量，默认 1，最大 {{ systemSettings.random_image_limit || 20 }}，仅 model=json 时生效</li>
                                </ul>
                            </div>
                        </div>
                    </div>
                </div>
</template>
<script setup>
import { computed, inject, onBeforeUnmount, ref } from 'vue';
import { settingsContext } from '@/utils/settingsAccess.js';
import { bytesToGb, gbToBytes } from '@/utils/byteSize.js';
import { copyToClipboard } from '@/utils/clipboard.js';
import Message from '@/utils/message.js';
const { systemSettings, activeSettingsTab, activeSettingsTabLabel, presetBuckets, hasPublicImageDomain, publicImageDomainUnavailable, publicImageDomainInputDisabled, publicImageDomainHint, handleFieldBlur, handleSelectChange, generatedApiToken, tokenGenerating, tokenCopied, copyApiToken, generateApiToken, generateRandomGraph, apiTokenExpiry, apiTokenCustomAmount, apiTokenCustomUnit, apiTokenExpirySaving, apiExpiryPresets, apiTokenExpiryHint, saveApiTokenExpiry } = inject(settingsContext);

// ---- PicGo 对接配置 ----
// Token 只在刚生成时存在于前端内存，所以配置片段能直接填入的只有那一次；
// 其他时候用占位符提示用户手动替换，不伪造凭据。
const picgoOrigin = computed(() => (typeof window !== 'undefined' && window.location?.origin) ? window.location.origin : '');
const picgoUploadURL = computed(() => `${picgoOrigin.value}/api/v1/upload`);
const picgoHeaderJSON = computed(() => JSON.stringify({ Authorization: `Bearer ${generatedApiToken.value || '<API Token>'}` }));
const picgoCoreConfig = computed(() => JSON.stringify({
    picBed: {
        current: 'web-uploader',
        uploader: 'web-uploader',
        'web-uploader': {
            url: picgoUploadURL.value,
            paramName: 'file',
            jsonPath: 'data.links.url',
            customHeader: picgoHeaderJSON.value,
            customBody: '',
        },
    },
}, null, 2));
const picgoConfigCopied = ref(false);
let picgoCopiedTimer;
const copyPicgoConfig = async () => {
    const ok = await copyToClipboard(picgoCoreConfig.value);
    if (!ok) { Message.error('复制失败，请手动复制配置'); return; }
    picgoConfigCopied.value = true;
    clearTimeout(picgoCopiedTimer);
    picgoCopiedTimer = setTimeout(() => { picgoConfigCopied.value = false; }, 2000);
    Message.success('已复制 PicGo-Core 配置');
};
onBeforeUnmount(() => { clearTimeout(picgoCopiedTimer); });

// 这些页签有本面板要渲染的表单字段
const FORM_TABS = ['storage', 'image', 'notifications', 'api'];
const hasFormPanel = computed(() => FORM_TABS.includes(activeSettingsTab.value));

// 配额在数据库里存字节，界面上用 GB 输入。
// 直接绑 v-model 到字节数会让用户输入「10」却得到 10 字节 —— 这是最容易
// 出错的地方，所以用一个只读展示值 + blur 时换算回写的模式。
const defaultQuotaGb = computed(() => bytesToGb(systemSettings.value.default_user_quota, 2));

function handleDefaultQuotaBlur(event) {
  const raw = String(event.target.value ?? '').trim();
  const gb = Number(raw);
  if (raw === '' || !Number.isFinite(gb) || gb < 0) {
    // 非法输入不提交，把输入框还原成当前真实值，避免界面上显示一个
    // 从未生效过的数字。
    event.target.value = defaultQuotaGb.value;
    return;
  }
  // 先更新本地值，让输入框立刻反映换算后的结果（例如 10.005 → 10.0）。
  systemSettings.value.default_user_quota = gbToBytes(gb);
  handleFieldBlur('default_user_quota', gbToBytes(gb));
  event.target.value = bytesToGb(gbToBytes(gb), 2);
}
</script>
