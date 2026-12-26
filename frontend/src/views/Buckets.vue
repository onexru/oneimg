<template>
  <div class="page-shell">
    <section class="page-header">
      <div class="page-actions">
        <button id="role-storage-config" type="button" class="soft-button" @click="roleStorageOpen = true">角色存储配置</button>
        <button @click="AddBucketModal" class="primary-button"><i class="ri-add-line" aria-hidden="true"></i>添加存储</button>
      </div>
    </section>

    <StorageAssignmentsPanel v-if="roleStorageOpen" @close="closeRoleStorage" />

    <!-- 加载中先用卡片骨架占位：原来是直接渲染空数组，接口慢/失败时整页只剩顶部按钮 -->
    <div v-if="bucketsLoading && !buckets.length" class="grid grid-cols-[repeat(auto-fill,minmax(min(100%,480px),1fr))] gap-4" role="status" aria-label="正在加载存储列表">
      <div v-for="n in 2" :key="n" class="surface animate-pulse" style="min-height: 12rem" aria-hidden="true"></div>
    </div>

    <div v-else-if="bucketsError" class="surface p-8 text-center" role="alert">
      <i class="ri-error-warning-line text-3xl text-amber-500" aria-hidden="true"></i>
      <p class="mt-2 text-sm text-slate-600 dark:text-slate-300">{{ bucketsError }}</p>
      <button type="button" class="soft-button mt-3" @click="GetBuckets">重试</button>
    </div>

    <div v-else-if="!buckets.length" class="surface p-8 text-center">
      <i class="ri-hard-drive-2-line text-3xl text-slate-300 dark:text-slate-600" aria-hidden="true"></i>
      <p class="mt-2 text-sm text-slate-500 dark:text-slate-400">还没有配置存储源</p>
      <button type="button" class="primary-button mt-3" @click="AddBucketModal">添加存储</button>
    </div>

    <!-- 多存储卡片列表 -->
    <!-- auto-fill 而非 auto-fit：auto-fit 会把空轨道折叠掉，只剩一个存储时
         该卡片被拉伸成整行宽（1156px）；auto-fill 保留空轨道，单卡片维持一列宽。 -->
    <div v-else id="storage-sources" class="grid grid-cols-[repeat(auto-fill,minmax(min(100%,480px),1fr))] gap-4">
      <div
        v-for="storage in buckets"
        :key="storage.key"
        class="surface storage-card relative min-w-0"
        :class="{ 'opacity-75': storage.disabled }"
      >
        <h3 class="surface-title mb-3">
          <i class="ri-hard-drive-2-line text-primary"></i>
          <span class="min-w-0 truncate">{{ storage.name }}</span>
          <span class="rounded-full bg-slate-100 px-2 py-0.5 text-[11px] font-normal text-slate-500 dark:bg-slate-800 dark:text-slate-400">
            {{ storage.type === 'default' ? '默认存储' : storage.type === 'r2' ? 'Cloudflare R2' : (storage.type || '未知').toUpperCase() }}
          </span>
          <span
            class="rounded-full px-2 py-0.5 text-xs"
            :class="storage.disabled
              ? 'bg-amber-100 text-amber-700 dark:bg-amber-500/10 dark:text-amber-300'
              : 'bg-emerald-100 text-emerald-700 dark:bg-emerald-500/10 dark:text-emerald-300'"
          >
            {{ storage.disabled ? '已停用' : '已启用' }}
          </span>
        </h3>

        <p v-if="storage.disabled" class="mb-4 rounded-xl border border-amber-200 bg-amber-50 px-3 py-2 text-xs text-amber-700 dark:border-amber-500/20 dark:bg-amber-500/10 dark:text-amber-300">
          已有文件保留；新上传、同步和图片访问暂不使用该存储源。
        </p>

        <div class="grid grid-cols-3 gap-3 mb-5">
          <div class="rounded-2xl border border-slate-200/70 bg-slate-50 p-3 dark:border-white/10 dark:bg-slate-900">
            <p class="text-xs text-gray-500 dark:text-gray-400 mb-1">{{ storage.type === 'default' ? '磁盘总容量' : '总容量' }}</p>
            <h4 class="text-lg font-bold text-gray-800 dark:text-white">{{ storage.total_readable || '--' }}</h4>
          </div>
          <div class="rounded-2xl border border-slate-200/70 bg-slate-50 p-3 dark:border-white/10 dark:bg-slate-900">
            <p class="text-xs text-gray-500 dark:text-gray-400 mb-1">{{ storage.type === 'default' ? '磁盘已用' : '已使用' }}</p>
            <h4 class="text-lg font-bold text-gray-800 dark:text-white">{{ storage.usage_readable }}</h4>
          </div>
          <div class="rounded-2xl border border-slate-200/70 bg-slate-50 p-3 dark:border-white/10 dark:bg-slate-900">
            <p class="text-xs text-gray-500 dark:text-gray-400 mb-1">{{ storage.type === 'default' ? '磁盘可用' : '剩余容量' }}</p>
            <h4 class="text-lg font-bold text-gray-800 dark:text-white">{{ storage.usage_free || '--' }}</h4>
          </div>
        </div>

        <div class="mb-5">
          <div class="flex items-center justify-between mb-2">
            <p class="text-sm text-gray-600 dark:text-gray-300">使用率：{{ clampUsage(storage.usage_percent).toFixed(1) }}%</p>
            <p class="text-xs text-gray-500 dark:text-gray-400">
              {{ storage.usage_readable }} / {{ storage.total_readable }}
            </p>
          </div>
          <div class="w-full h-2 bg-gray-200 dark:bg-dark-300 rounded-full overflow-hidden">
            <div
              class="h-full bg-blue-500 dark:bg-blue-400 rounded-full transition-all duration-500"
              :style="{ width: `${clampUsage(storage.usage_percent)}%` }"
            ></div>
          </div>
        </div>

        <div class="storage-card-actions flex flex-nowrap items-center justify-end gap-1.5 pt-3 border-t border-gray-200 dark:border-dark-300">
          <button
            type="button"
            :disabled="testingBucketId === storage.id"
            @click="TestSavedBucket(storage)"
            class="soft-button text-sm disabled:cursor-not-allowed disabled:opacity-60"
          >
            <i :class="testingBucketId === storage.id ? 'ri-loader-4-line icon-spin' : 'ri-pulse-line'"></i>
            {{ testingBucketId === storage.id ? '测试中' : '测试连接' }}
          </button>
          <template v-if="storage.type !== 'default'">
            <button
              type="button"
              :disabled="togglingBucketId === storage.id"
              @click="ToggleBucketEnabled(storage)"
              class="soft-button text-sm disabled:cursor-wait disabled:opacity-60">
              <i :class="togglingBucketId === storage.id ? 'ri-loader-4-line icon-spin' : (storage.disabled ? 'ri-play-circle-line' : 'ri-pause-circle-line')"></i>
              {{ togglingBucketId === storage.id ? '处理中' : (storage.disabled ? '启用存储' : '临时停用') }}
            </button>
            <button
              @click="UpdateBucketModal(storage)"
              class="soft-button text-sm">
              <i class="ri-edit-fill"></i>
              编辑
            </button>
            <button
              @click="DeleteBucketModal(storage.id)"
              class="danger-button text-sm">
              <i class="ri-delete-bin-7-fill"></i>
              删除存储
            </button>
          </template>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup>
import StorageAssignmentsPanel from '@/components/buckets/StorageAssignmentsPanel.vue'
import { clampUsage } from '@/utils/batchResults.js'
import { isReplicaDeleteFailure } from '@/utils/forceDelete.js';
import { ref, onMounted, watch } from 'vue';
import { useRoute, useRouter } from 'vue-router';
const route = useRoute(), router = useRouter();
const roleStorageOpen = ref(route.hash === '#assignments');
watch(() => route.hash, hash => { if (hash === '#assignments') roleStorageOpen.value = true; });
function closeRoleStorage() {
  roleStorageOpen.value = false;
  if (route.hash === '#assignments') router.replace({ hash: '' });
}
import message from '@/utils/message.js';
const buckets = ref([]);
// 三态：加载中给骨架、失败给原因和重试、真的没有才显示空态。
// 之前只有一条空数组渲染，接口挂掉时页面就是一片空白，用户不知道要不要等。
const bucketsLoading = ref(true);
const bucketsError = ref('');
const testingBucketId = ref(null);
const testingDraft = ref(false);
const togglingBucketId = ref(null);

const typeSpecificFields = {
  s3: [
    { name: 's3_endpoint', label: 'Endpoint', type: 'text', placeholder: '请输入 Endpoint', required: true},
    { name: 's3_access_key', label: 'AccessKey', type: 'password', placeholder: '请输入 AccessKey', required: true},
    { name: 's3_secret_key', label: 'SecretKey', type: 'password', placeholder: '请输入 SecretKey', required: true},
    { name: 's3_bucket', label: 'Bucket', type: 'text', placeholder: '请输入 Bucket', required: true},
    { name: 'capacity', label: '容量大小', type: 'number', placeholder: '请输入容量大小，单位 GB', required: true}
  ],
  r2: [
    { name: 'r2_endpoint', label: 'R2 S3 API 地址', type: 'text', placeholder: 'https://<account-id>.r2.cloudflarestorage.com', required: true},
    { name: 'r2_access_key', label: 'AccessKey', type: 'password', placeholder: '请输入 AccessKey', required: true},
    { name: 'r2_secret_key', label: 'SecretKey', type: 'password', placeholder: '请输入 SecretKey', required: true},
    { name: 'r2_bucket', label: 'Bucket', type: 'text', placeholder: '请输入 Bucket', required: true},
    { name: 'r2_cdn_domain', label: '自定义 CDN / 访问域名', type: 'text', placeholder: 'https://img.example.com（可选）', required: false, tip: '留空使用 R2 签名直链；仅影响读取，不改变上传地址。' },
    { name: 'r2_cdn_mode', label: 'CDN 访问方式', type: 'select', defaultValue: 'public', required: false,
      options: [{ label: '桶绑定域名 / 公开 CDN', value: 'public' }, { label: '私有桶签名反代', value: 'signed_proxy' }],
      tip: '签名反代需配置回源 Host，并完整保留路径和查询参数。' },
    { name: 'capacity', label: '容量大小', type: 'number', placeholder: '请输入容量大小，单位 GB', required: true}
  ],
  ftp: [
    { name: 'ftp_host', label: 'Host', type: 'text', placeholder: '请输入 Host', required: true, tip: '无需填写 ftp:// 或者 sftp://'},
    { name: 'ftp_port', label: 'Port', type: 'number', placeholder: 'FTP 默认端口号 21', required: false, defaultValue: 21 },
    { name: 'ftp_user', label: 'Username', type: 'text', placeholder: '请输入 Username', required: true},
    { name: 'ftp_pass', label: 'Password', type: 'password', placeholder: '请输入 Password', required: true},
    { name: 'capacity', label: '容量大小', type: 'number', placeholder: '请输入容量大小，单位 GB', required: true}
  ],
  webdav: [
    { name: 'webdav_url', label: 'URL', type: 'text', placeholder: '请填写 WebDav 地址', required: true},
    { name: 'webdav_user', label: 'Username', type: 'text', placeholder: '请输入 Username', required: true},
    { name: 'webdav_pass', label: 'Password', type: 'password', placeholder: '请输入 Password', required: true},
    { name: 'capacity', label: '容量大小', type: 'number', placeholder: '请输入容量大小，单位 GB', required: true}
  ],
  telegram: [
    { name: 'tg_bot_token', label: 'Bot Token', type: 'password', placeholder: '请输入 Token', required: true},
    { name: 'tg_receivers', label: 'Chat ID', type: 'text', placeholder: '请输入 Chat ID', required: true}
  ]
};

// Username 已改为明文回显（编辑时能直接看到当前用户名），只有口令/密钥类字段脱敏
const sensitiveFields = ['s3_access_key', 's3_secret_key', 'r2_access_key', 'r2_secret_key', 'ftp_pass', 'webdav_pass', 'tg_bot_token'];

// 添加存储弹窗
const AddBucketModal = () => {
  const baseFields = [
    {
      name: 'name',
      label: '存储名称',
      type: 'text',
      placeholder: '请输入存储名称',
      required: true,
      tip: '存储名称不能超过10个字符',
    },
    {
      name: 'type',
      label: '存储类型',
      type: 'select',
      options: [
        { label: '请选择存储类型', value: '', disabled: true },
        { label: 'S3', value: 's3' },
        { label: 'Cloudflare R2', value: 'r2' },
        { label: 'FTP', value: 'ftp' },
        { label: 'WebDav', value: 'webdav' },
        { label: 'Telegram', value: 'telegram' },
      ],
      required: true,
      onChange: (_, type) => {
        modal.appendFormFields(typeSpecificFields[type] || [], ['name', 'type']);
      }
    }
  ];

  const modal = new PopupModal({
    title: '添加存储',
    type: 'form',
    formFields: baseFields,
    formSubmit: async (modal, formData) => {
      try {
        if (!formData.name || !formData.type) {
          message.warning('请填写存储名称和选择存储类型');
          return;
        }
        const response = await fetch('/api/buckets', {
          method: 'POST',
          headers: {
            'Content-Type': 'application/json',
            'X-Requested-With': 'XMLHttpRequest'
          },
          body: JSON.stringify(formData)
        });
        const result = await response.json();
        if (response.ok && result.code === 200) {
          message.success('存储添加成功');
          modal.close();
          GetBuckets();
        } else {
          message.error(result.message || '添加存储失败');
        }
      } catch (error) {
        console.error('添加存储失败:', error);
        message.error('添加存储失败，请稍后重试');
      }
    },
    buttons: [
      {
        text: '取消',
        type: 'default',
        callback: () => {
          modal.close();
        }
      },
      {
        text: '测试连接',
        type: 'default',
        busyText: '测试中',
        callback: (_, formData) => TestDraftBucket(formData)
      },
      {
        text: '确认添加',
        type: 'primary',
        callback: (modal) => {
          modal.submitForm();
        }
      }
    ]
  });

  modal.open();
};

// 更新存储弹窗
const UpdateBucketModal = (bucket) => {
  const setValue = typeSpecificFields[bucket.type].map(field => {
    const configured = sensitiveFields.includes(field.name) && !!bucket.config?.[`${field.name}_configured`];
    const unreadable = bucket.config?.[`${field.name}_unreadable`] === true;
    return {
      ...field,
      defaultValue: field.name == 'capacity' ? formatCapacity(bucket[field.name]) : (bucket.config[field.name] ?? field.defaultValue ?? ''),
      placeholder: unreadable ? '原配置无法解密，请重新填写' : configured ? '已配置，留空表示不修改' : field.placeholder,
      tip: unreadable ? '配置密钥已变更，原值无法解密；请填写完整后保存，将用当前密钥重新加密' : configured ? '当前已配置，后端不会返回明文；留空表示继续使用原值' : field.tip,
      required: sensitiveFields.includes(field.name) ? (unreadable || !configured) : field.required,
    };
  });
  const modal = new PopupModal({
    title: '编辑存储',
    type: 'form',
    formFields: [
      { name: 'name', label: '存储名称', type: 'text', placeholder: '请输入存储名称', required: true, defaultValue: bucket.name },
      { name: 'type', label: '存储类型', type: 'select', disabled: true,
      tip: '存储类型不可修改；\n修改配置会导致已有的图片无法访问，请谨慎操作',
      options: [
        { label: '请选择存储类型', value: '', disabled: true },
        { label: 'S3', value: 's3' },
        { label: 'Cloudflare R2', value: 'r2' },
        { label: 'FTP', value: 'ftp' },
        { label: 'WebDav', value: 'webdav' },
        { label: 'Telegram', value: 'telegram' },
      ], required: true, defaultValue: bucket.type },
      ...setValue
    ],
    formSubmit: async (modal, formData) => {
      try {
        if (!formData.name || !formData.type) {
          message.warning('请填写存储名称和选择存储类型');
          return;
        }
        const response = await fetch(`/api/buckets/update/${bucket.id}`, {
          method: 'POST',
          headers: {
            'Content-Type': 'application/json',
            'X-Requested-With': 'XMLHttpRequest'
          },
          body: JSON.stringify(formData)
        });
        const result = await response.json();
        if (response.ok && result.code === 200) {
          message.success('存储更新成功');
          modal.close();
          GetBuckets();
        } else {
          message.error(result.message || '更新存储失败');
        }
      } catch (error) {
        console.error('更新存储失败:', error);
        message.error('更新存储失败，请稍后重试');
      }
    },
    buttons: [
      {
        text: '取消',
        type: 'default',
        callback: () => {
          modal.close();
        }
      },
      {
        text: '测试连接',
        type: 'default',
        busyText: '测试中',
        callback: (_, formData) => TestDraftBucket(formData, bucket.id)
      },
      {
        text: '确认更新',
        type: 'primary',
        callback: (modal) => {
          modal.submitForm();
        }
      }
    ]
  });
  modal.open();
}

const runBucketConnectionTest = async (payload) => {
  const response = await fetch('/api/buckets/test', {
    method: 'POST',
    headers: {
      'Content-Type': 'application/json',
      'X-Requested-With': 'XMLHttpRequest'
    },
    body: JSON.stringify(payload)
  });
  const result = await response.json();
  if (!response.ok || result.code !== 200) {
    throw new Error(result.message || '存储连接测试失败');
  }
  return result.data?.detail || '存储配置可用';
};

const TestDraftBucket = async (formData, bucketId = 0) => {
  if (testingDraft.value) return;
  if (!formData?.type) {
    message.warning('请先选择存储类型');
    return;
  }
  testingDraft.value = true;
  try {
    const payload = { ...formData };
    if (bucketId) payload.id = bucketId;
    const detail = await runBucketConnectionTest(payload);
    message.success(`连接测试成功：${detail}`);
  } catch (error) {
    console.error('存储连接测试失败:', error);
    message.error(error.message || '存储连接测试失败');
  } finally {
    testingDraft.value = false;
  }
};

const TestSavedBucket = async (storage) => {
  if (testingBucketId.value !== null) return;
  testingBucketId.value = storage.id;
  try {
    const detail = await runBucketConnectionTest({ id: storage.id });
    message.success(`连接测试成功：${detail}`);
  } catch (error) {
    console.error('存储连接测试失败:', error);
    message.error(error.message || '存储连接测试失败');
  } finally {
    testingBucketId.value = null;
  }
};

const ToggleBucketEnabled = async (storage) => {
  if (togglingBucketId.value !== null) return;
  togglingBucketId.value = storage.id;
  const enabled = storage.disabled === true;
  try {
    const response = await fetch(`/api/buckets/${storage.id}/enabled`, {
      method: 'PUT',
      headers: {
        'Content-Type': 'application/json',
        'X-Requested-With': 'XMLHttpRequest'
      },
      body: JSON.stringify({ enabled })
    });
    const result = await response.json();
    if (!response.ok || result.code !== 200) {
      throw new Error(result.message || '更新存储源状态失败');
    }
    storage.disabled = result.data?.disabled === true;
    message.success(result.message || (enabled ? '存储源已启用' : '存储源已临时停用'));
  } catch (error) {
    console.error('更新存储源状态失败:', error);
    message.error(error.message || '更新存储源状态失败');
  } finally {
    togglingBucketId.value = null;
  }
};

const requestDeleteBucket = async (id, force = false) => {
  const response = await fetch(`/api/buckets/${id}${force ? '?force=1' : ''}`, {
    method: 'DELETE',
    headers: {
      'Content-Type': 'application/json',
      'X-Requested-With': 'XMLHttpRequest'
    }
  });
  let result = {};
  try { result = await response.json(); } catch { /* 非 JSON（如反代错误页）走下面的兜底文案 */ }
  if (!response.ok || result.code !== 200) {
    const error = new Error(result.message || '删除存储失败');
    error.status = response.status;
    throw error;
  }
  return result;
};

// 副本删不掉（多半是存储配置失效/网络不可达）时，给出「强制删除」选项：
// 强制删除会连同存储源配置与记录一起移除，远端残留文件不再受本系统管理。
const confirmForceDeleteBucket = (id) => {
  const modal = new PopupModal({
    title: '强制删除存储源',
    type: 'confirm',
    content: `
      <div class="space-y-2 text-sm">
        <p>部分文件副本未能从存储源删除（可能是存储配置失效或网络不可达）。</p>
        <p class="text-red-500">强制删除会直接移除该存储源配置、图片记录与副本记录，不再尝试从远端存储删除文件；已上传的文件会残留在远端，无法通过本系统清理，操作不可恢复。</p>
      </div>
    `,
    buttons: [
      {
        text: '取消',
        type: 'default',
        callback: (modal) => modal.close()
      },
      {
        text: '强制删除',
        type: 'danger',
        busyText: '强制删除中…',
        callback: async (modal) => {
          try {
            await requestDeleteBucket(id, true);
            modal.close();
            message.success('存储源已强制删除，未能删除的文件副本可能残留在远端');
            GetBuckets();
          } catch (error) {
            console.error('强制删除存储失败:', error);
            message.error(error.message || '强制删除存储失败，请稍后重试');
          }
        }
      }
    ]
  });
  modal.open();
};

// 删除存储弹窗
const DeleteBucketModal = (id) => {
  const modal = new PopupModal({
    title: '删除存储',
    content: `
      <p>确定要删除该存储吗？</p>
      <p class="text-red-500">注意：存储下的图片存储信息也会一并删除（源文件除外），请谨慎操作！</p>
    `,
    type: 'confirm',
    buttons: [
      {
        text: '取消',
        type: 'default',
        callback: (modal) => modal.close()
      },
      {
        text: '确认删除',
        type: 'danger',
        busyText: '删除中…',
        callback: async (modal) => {
          try {
            const result = await requestDeleteBucket(id);
            modal.close();
            message.success(result.message || '存储删除成功');
            GetBuckets();
          } catch (error) {
            console.error('删除存储失败:', error);
            if (isReplicaDeleteFailure(error)) {
              modal.close();
              confirmForceDeleteBucket(id);
              return;
            }
            message.error(error.message || '删除存储失败，请稍后重试');
          }
        }
      }
    ]
  });
  modal.open();
};

// 获取存储列表
const GetBuckets = async () => {
  bucketsLoading.value = true;
  bucketsError.value = '';
  try {
    const response = await fetch('/api/buckets', {
      method: 'GET',
      headers: {
        'Content-Type': 'application/json',
        'X-Requested-With': 'XMLHttpRequest'
      }
    });
    const result = await response.json();
    if (response.ok && result.code === 200) {
      buckets.value = result.data;
    } else {
      bucketsError.value = result.message || '获取存储列表失败';
      message.error(bucketsError.value);
    }
  } catch (error) {
    console.error('获取存储列表失败:', error);
    bucketsError.value = '网络异常，没能加载存储列表';
    message.error('获取存储列表失败，请稍后重试');
  } finally {
    bucketsLoading.value = false;
  }
};

// 辅助函数，存储容量转换 B -> GB
const formatCapacity = (value) => {
  if (!value) return '0';
  return (value / 1024 / 1024 / 1024).toFixed(2);
};

onMounted(() => {
  GetBuckets();
});
</script>

<style scoped>
.storage-card {
  container-type: inline-size;
}

.storage-card-actions > button {
  flex: 0 0 auto;
  height: 40px;
  padding: 0 12px;
  gap: 6px;
  white-space: nowrap;
}

@container (max-width: 400px) {
  .storage-card-actions > button {
    padding-inline: 8px;
    gap: 4px;
    font-size: 12px;
  }
}

@container (max-width: 340px) {
  .storage-card-actions > button > i {
    display: none;
  }
}
</style>
