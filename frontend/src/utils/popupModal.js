import { applyFeedbackStyles } from './feedbackStyles.js';
import { OVERLAY_LAYERS, activateDialog, nextDialogLayer } from './overlay.js';

class PopupModal {
  constructor(options = {}) {
    this.defaults = {
      id: `modal-${Date.now()}-${Math.random().toString(36).slice(2)}`,
      title: '提示',
      content: '',
      type: 'default',
      width: 'auto',
      showClose: true,
      closeLabel: '关闭弹窗',
      showFooter: true,
      mask: true,
      maskClose: true,
      zIndex: nextDialogLayer(),
      buttons: [
        { text: '取消', type: 'default', callback: (modal) => modal.close() },
        { text: '确认', type: 'primary', callback: null }
      ],
      formFields: [],
      formSubmit: null,
      onOpen: null,
      onClose: null,
      // 关闭动画「开始时」的回调，与 onClose（动画结束）区分开
      onCloseStart: null,
      // 以下为 Vue 宿主模式（PopupModalShell）使用的扩展项
      icon: '',
      subtitle: '',
      confirmText: '',
      contentMaxHeight: ''
    };

    this.config = { ...this.defaults, ...options };
    this.state = { isOpen: false, formData: {}, busy: false, pending: null };

    if (this.config.type === 'form' && this.config.formFields.length) {
      this.config.formFields.forEach(field => {
        this.state.formData[field.name] = field.defaultValue || '';
      });
    }

    this.createElements();
    this.bindMaskEvent();
  }

  createElements() {
    // 宽度必须受视口约束：md 是 500px，在 390px 手机屏上会横向溢出。
    // 用内联 min()，不依赖 Tailwind 任意值对嵌套 calc 的解析。
    const widthMap = { sm: 380, md: 500, lg: 700, full: '90vw', auto: 500 };
    const width = widthMap[this.config.width] ?? 500;

    this.mask = document.createElement('div');
    this.mask.id = `${this.config.id}-mask`;
    this.mask.className = 'fixed inset-0 bg-slate-900/40 backdrop-blur-[2px] transition-opacity duration-300 opacity-0 pointer-events-none';
    this.mask.style.zIndex = this.config.zIndex - 1;
    document.body.appendChild(this.mask);

    this.modal = document.createElement('div');
    this.modal.id = this.config.id;
    // flex 纵向 + max-h：内容超长时只有中间区滚动，标题和底部按钮始终可见。
    // 之前是整体 max-h，长表单会把「保存」按钮顶到屏幕外。
    this.modal.className = `fixed top-1/2 left-1/2 -translate-x-1/2 -translate-y-1/2 scale-95 opacity-0 transition-all duration-300 pointer-events-none flex flex-col max-h-[min(90dvh,calc(100dvh-24px))] rounded-2xl border border-slate-200 bg-white shadow-xl dark:border-white/10 dark:bg-slate-900`;
    this.modal.style.zIndex = this.config.zIndex;
    this.modal.style.width = typeof width === 'number' ? `min(${width}px, calc(100vw - 24px))` : `min(${width}, calc(100vw - 24px))`;

    this.header = document.createElement('div');
    this.header.className = 'px-6 py-4 border-b border-light-200 dark:border-dark-100 flex justify-between items-center gap-3';

    const heading = document.createElement('div');
    heading.className = 'min-w-0';

    this.titleEl = document.createElement('h3');
    this.titleEl.className = 'font-semibold text-lg text-dark-300 dark:text-light-100 truncate';
    this.titleEl.id = `${this.config.id}-title`;
    if (this.config.icon) {
      const icon = document.createElement('i');
      icon.className = `${this.config.icon} mr-1.5 align-[-2px] text-primary`;
      icon.setAttribute('aria-hidden', 'true');
      this.titleEl.appendChild(icon);
    }
    this.titleEl.appendChild(document.createTextNode(this.config.title));
    heading.appendChild(this.titleEl);

    // 副标题：说明「这个弹窗会影响什么」，不是所有弹窗都需要
    if (this.config.subtitle) {
      this.subtitleEl = document.createElement('p');
      this.subtitleEl.className = 'mt-1 text-[13px] leading-5 text-secondary';
      this.subtitleEl.textContent = this.config.subtitle;
      heading.appendChild(this.subtitleEl);
    }
    this.header.appendChild(heading);

    if (this.config.showClose) {
      this.closeBtn = document.createElement('button');
      this.closeBtn.type = 'button';
      this.closeBtn.setAttribute('aria-label', this.config.closeLabel || '关闭弹窗');
      this.closeBtn.className = 'w-8 h-8 shrink-0 flex items-center justify-center rounded-lg text-secondary hover:text-danger transition-colors';
      this.closeBtn.innerHTML = '<i class="ri-close-fill font-bold text-[1.35rem]"></i>';
      this.closeBtn.addEventListener('click', () => this.close());
      this.header.appendChild(this.closeBtn);
    }
    this.modal.appendChild(this.header);

    this.content = document.createElement('div');
    this.content.style.minHeight = '0';
    this.content.style.overflowWrap = 'anywhere';
    this.content.style.overflowY = 'auto';
    // 用 flex:1 吃掉剩余高度，比写死 60vh 更贴合实际可用空间：
    // 矮屏（手机横屏）不会把内容压成一条缝，高屏也不会提前出现滚动条。
    this.content.style.flex = '1 1 auto';
    if (this.config.contentMaxHeight) this.content.style.maxHeight = this.config.contentMaxHeight;

    if (this.config.contentEl) {
      // Vue 宿主模式：内容区交给外部渲染，内边距由内容自己控制
      this.content.className = 'min-h-0';
      this.content.appendChild(this.config.contentEl);
    } else {
      this.content.className = 'px-6 py-5';
      if (this.config.type === 'form') {
        this.renderFormContent();
      } else {
        this.content.innerHTML = this.config.content;
      }
    }
    this.modal.appendChild(this.content);

    if (this.config.showFooter) {
      this.footer = document.createElement('div');
      this.footer.className = 'px-6 py-4 border-t border-light-200 dark:border-dark-100 flex flex-wrap justify-end gap-3';
      if (this.config.footerEl) {
        // 同上：按钮由外部渲染，避免再写一套按钮样式
        this.footer.appendChild(this.config.footerEl);
      } else {
        this.renderButtons();
      }
      this.modal.appendChild(this.footer);
    }

    document.body.appendChild(this.modal);
  }

  bindMaskEvent() {
    if (this.config.mask && this.config.maskClose) {
      this.maskClickHandler = () => {
        if (this.state.isOpen) this.close();
      };
      this.mask.addEventListener('click', this.maskClickHandler);
    }
  }

  renderFormContent() {
    this.content.innerHTML = '';
    const form = document.createElement('form');
    form.className = 'space-y-4';

    // 不给表单设置 method/action：这里所有提交都由 JS 发起，绝不能让它能原生
    // 提交。以前写的是 method=post + action=location.pathname，一旦某个浏览器
    // 扩展/密码管理器或隐式提交真的执行了原生提交，就会把表单数据 POST 到当前
    // 页面路径（例如 /buckets），没有对应路由，直接 405。
    form.addEventListener('submit', (e) => {
      e.preventDefault();
      e.stopPropagation();
      e.stopImmediatePropagation();
      this.handleFormSubmit();
      return false;
    });

    this.config.formFields.forEach(field => {
      const fieldGroup = document.createElement('div');
      fieldGroup.className = 'space-y-2';

      const label = document.createElement('label');
      label.className = 'block text-sm font-medium text-dark-300 dark:text-light-100';
      label.textContent = field.label;
      if (field.required) label.innerHTML += '<span class="text-danger ml-1">*</span>';
      fieldGroup.appendChild(label);

      let input;
      switch (field.type) {
        case 'textarea':
          input = document.createElement('textarea');
          input.className = 'w-full px-3 py-2 border border-light-200 dark:border-dark-100 rounded-md bg-light-100 dark:bg-dark-300 focus:outline-none focus:ring-1 focus:ring-primary focus:border-primary';
          input.rows = field.rows || 3;
          input.placeholder = field.placeholder || '';
          break;
        
        case 'select':
          input = document.createElement('select');
          input.className = 'w-full px-3 py-2 border border-light-200 dark:border-dark-100 rounded-md bg-light-100 dark:bg-dark-300 focus:outline-none focus:ring-1 focus:ring-primary focus:border-primary';
          if (field.options && field.options.length) {
            field.options.forEach(opt => {
              const option = document.createElement('option');
              option.value = opt.value;
              option.textContent = opt.label;
              option.disabled = opt.disabled || false;
              if (opt.value === this.state.formData[field.name]) option.selected = true;
              input.appendChild(option);
            });
          }
          break;
        
        default:
          input = document.createElement('input');
          input.type = field.type || 'text';
          input.className = 'w-full px-3 py-2 border border-light-200 dark:border-dark-100 rounded-md bg-light-100 dark:bg-dark-300 focus:outline-none focus:ring-1 focus:ring-primary focus:border-primary';
          input.placeholder = field.placeholder || '';
          break;
      }

      input.name = field.name;
      input.id = `${this.titleEl.id}-${field.name}`;
      label.htmlFor = input.id;
      input.value = this.state.formData[field.name] || '';
      if (field.required) input.required = true;
      if (field.disabled) input.disabled = true;
      // 输入长度限制交给浏览器原生 maxlength，避免用户在超长内容上白填一遍
      if (field.maxlength) input.maxLength = field.maxlength;

      // 只靠 change（失焦才触发）会漏掉「输入后直接点按钮」的场景：
      // 部分浏览器点击按钮不会先让输入框失焦，提交时 formData 还是旧值。
      // 监听 input 实时同步，change 继续负责 select 与 onChange 回调。
      input.addEventListener('input', (e) => {
        this.state.formData[field.name] = e.target.value;
      });
      input.addEventListener('change', (e) => {
        this.state.formData[field.name] = e.target.value;
        if (field.onChange) field.onChange(this, e.target.value);
      });

      input.addEventListener('keydown', (e) => {
        if (e.key !== 'Enter' || field.type === 'textarea') return;
        // 中文/日文输入法选词时的回车不是提交：isComposing / keyCode 229
        // 直接拦截，否则打拼音按回车确认候选词会把半成品提交出去。
        if (e.isComposing || e.keyCode === 229) return;
        e.preventDefault();
        this.clickPrimaryButton();
      });

      // 密码类字段加「显示 / 隐藏明文」切换：输入密钥、口令时看不见内容没法核对
      // 是否输错，尤其长随机字符串；切换只改 input.type，不改变提交值。
      if (field.type === 'password') {
        const wrapper = document.createElement('div');
        wrapper.className = 'relative';
        input.style.paddingRight = '2.5rem';
        const toggle = document.createElement('button');
        toggle.type = 'button';
        toggle.tabIndex = -1;
        toggle.className = 'absolute right-2.5 top-1/2 -translate-y-1/2 flex h-7 w-7 items-center justify-center rounded-md text-secondary hover:text-primary transition-colors';
        const syncToggle = (visible) => {
          input.type = visible ? 'text' : 'password';
          toggle.innerHTML = `<i class="${visible ? 'ri-eye-off-line' : 'ri-eye-line'}" aria-hidden="true"></i>`;
          const action = visible ? '隐藏' : '显示';
          toggle.setAttribute('aria-label', `${action}${field.label || ''}明文`);
          toggle.setAttribute('aria-pressed', String(visible));
          toggle.title = `${action}明文`;
        };
        syncToggle(false);
        toggle.addEventListener('click', () => syncToggle(input.type === 'password'));
        wrapper.append(input, toggle);
        fieldGroup.appendChild(wrapper);
      } else {
        fieldGroup.appendChild(input);
      }

      if (field.tip) {
        const tip = document.createElement('p');
        tip.className = 'text-xs text-secondary';
        tip.classList.add('whitespace-pre-line', 'break-words');
        tip.textContent = field.tip;
        fieldGroup.appendChild(tip);
      }

      form.appendChild(fieldGroup);
    });

    this.content.appendChild(form);
  }

  renderButtons() {
    this.footer.innerHTML = '';
    this.config.buttons.forEach((btn) => {
      const button = document.createElement('button');
      
      button.type = 'button';
      
      // 弹性布局这一层不能省：图标要作为 flex 子项被「块化」，
      // 旋转才和存储卡片下那个「测试连接」按钮（.soft-button，本身是 inline-flex）一致。
      // 裸 block 按钮里的 <i> 仍是行内元素，transform 会被忽略。
      const btnStyles = {
        default: 'inline-flex items-center justify-center gap-2 px-4 py-2 border border-light-200 dark:border-dark-100 rounded-md text-dark-300 dark:text-light-100 bg-white dark:bg-dark-200 hover:bg-light-100 dark:hover:bg-dark-300 transition-colors disabled:cursor-not-allowed disabled:opacity-60',
        primary: 'inline-flex items-center justify-center gap-2 px-4 py-2 rounded-md text-white bg-primary hover:bg-primary-dark transition-colors disabled:cursor-not-allowed disabled:opacity-60',
        danger: 'inline-flex items-center justify-center gap-2 px-4 py-2 rounded-md text-white bg-danger hover:bg-danger/90 transition-colors disabled:cursor-not-allowed disabled:opacity-60'
      };
      button.className = btnStyles[btn.type] || btnStyles.default;
      button.dataset.buttonType = btn.type || 'default';
      button.textContent = btn.text;
      // 每颗按钮自己的「处理中」文案：测试连接要显示「测试中」，
      // 确认添加显示「处理中…」，不该共用一套。
      if (btn.busyText) button.dataset.busyText = btn.busyText;

      button.addEventListener('click', async () => {
        // 连点防护：慢网络下「确认添加 / 重置密码」被点两下会发两次写请求，
        // 结果是两个同名存储、或两个新密码（后弹的盖掉前一个，用户存的已失效）。
        if (this.state.busy) return;
        // 谁被点，谁显示处理中：之前这里不传触发按钮，setBusy 一律去点亮
        // 主按钮，于是点「测试连接」时亮的是「确认添加」，用户以为在提交。
        this.setBusy(true, button);
        try {
          if (typeof btn.callback !== 'function') {
            this.close();
            return;
          }
          await btn.callback(this, this.state.formData);
          // 有的主按钮只是把提交转交给表单（submitForm()），真正的请求在
          // handleFormSubmit 里。必须等它结束才解锁，否则按钮会在请求发出前
          // 就恢复可点，连点防护就白做了。
          if (this.state.pending) await this.state.pending;
        } catch (error) {
          // 回调里已经给过用户提示的居多；这里只兜住未处理的异常，别让它变成
          // unhandled rejection 悄悄丢掉，同时保证按钮一定能恢复可点。
          console.error('弹窗按钮回调失败:', error);
        } finally {
          this.setBusy(false);
        }
      });

      this.footer.appendChild(button);
    });
  }

  /**
   * 提交中状态：禁用底部全部按钮，只把「触发这一轮的那个按钮」换成
   * 带转圈图标的处理中文案（没有触发按钮时——例如表单回车提交——退回主按钮）。
   * 结束后恢复原文案；文案在点下去时记录，避免恢复成别的按钮的字。
   *
   * 转圈图标用 .icon-spin：它既绕自身中心、又画的是不对称环。
   * 直接给 remixicon 的 <i> 加 animate-spin 不行——行内元素上的 transform
   * 会被忽略；而换成 ri-loader-4-line 字形本身四重对称，转 90° 就回到原样，
   * 看起来是抖动而不是自转。详见 main.css 里 .icon-spin 的注释。
   */
  setBusy(busy, trigger) {
    if (!this.footer) return;
    this.state.busy = busy;
    const buttons = [...this.footer.querySelectorAll('button')];
    for (const button of buttons) button.disabled = busy;
    if (busy) {
      // 已经在显示处理中的按钮保持不动：主按钮点击后会把提交转交给表单，
      // handleFormSubmit 会再调一次 setBusy(true)，不能让它把标记挪走。
      if (this.footer.querySelector('button[data-busy-label]')) return;
      const target = trigger instanceof HTMLElement
        ? trigger
        : buttons.find(button => ['primary', 'danger'].includes(button.dataset.buttonType));
      if (!target) return;
      target.dataset.busyLabel = target.textContent.trim();
      target.classList.add('is-busy');
      target.setAttribute('aria-busy', 'true');
      const icon = document.createElement('i');
      icon.className = 'ri-loader-4-line icon-spin';
      icon.setAttribute('aria-hidden', 'true');
      target.textContent = '';
      target.append(icon, document.createTextNode(target.dataset.busyText || '处理中…'));
    } else {
      const marked = this.footer.querySelector('button[data-busy-label]');
      if (marked) {
        marked.textContent = marked.dataset.busyLabel;
        delete marked.dataset.busyLabel;
        marked.classList.remove('is-busy');
        marked.removeAttribute('aria-busy');
      }
    }
  }

  /**
   * 回车提交：优先主按钮，其次危险按钮。之前按 class 里是否含 bg-primary
   * 查找，主按钮是 danger 的表单（如只有「删除」确认）按回车会毫无反应。
   */
  clickPrimaryButton() {
    if (!this.footer) return;
    const target = this.footer.querySelector('button[data-button-type="primary"]')
      || this.footer.querySelector('button[data-button-type="danger"]');
    if (target) target.click();
  }

  /**
   * 表单提交入口。按钮点击（含 Enter 转成的点击）最终都会走到这里，
   * 所以「正在提交」的去重放在这一层：同一轮重复触发直接复用同一个 Promise，
   * 不会因为「按钮回调里再调用 submitForm」这种嵌套调用把自己锁死。
   */
  async handleFormSubmit() {
    const submit = this.config.formSubmit;
    if (typeof submit !== 'function') {
      this.close();
      return;
    }
    if (this.state.pending) return this.state.pending;
    this.setBusy(true);
    this.state.pending = (async () => {
      try {
        await submit(this, this.state.formData);
      } finally {
        this.state.pending = null;
        this.setBusy(false);
      }
    })();
    return this.state.pending;
  }

  /**
   * 主动提交表单。底部按钮回调统一调用它，不要再 dispatchEvent('submit')：
   * `new Event('submit', { bubbles: true })` 默认 cancelable=false，监听器里的
   * preventDefault() 无法取消默认行为；一旦宿主环境把 submit 事件当作原生
   * 提交执行，表单就会把字段 POST 到当前页面路径（405）。
   */
  submitForm() {
    return this.handleFormSubmit();
  }

  open() {
    if (this.state.isOpen) return;
    // 复用实例时，上次关闭的 onClose 可能还没执行就被取消了；
    // 这里补发一次，保证「每次 open 都有对应的 close 回调」这个约定不被打破。
    if (this.closeModalTimer) {
      clearTimeout(this.closeModalTimer);
      if (typeof this.config.onClose === 'function') this.config.onClose(this);
    }
    clearTimeout(this.closeMaskTimer);
    this.modal.style.zIndex = Math.max(nextDialogLayer(), Number(this.config.zIndex) || OVERLAY_LAYERS.dialog);
    this.mask.style.zIndex = Number(this.modal.style.zIndex) - 1;
    if (!this.modal.isConnected) document.body.appendChild(this.modal);
    if (!this.mask.isConnected) document.body.appendChild(this.mask);
    if (this.config.mask) {
      this.mask.classList.remove('pointer-events-none');
      setTimeout(() => {
        this.mask.classList.remove('opacity-0');
        this.mask.classList.add('opacity-100');
      }, 10);
    }
    
    this.modal.inert = false;
    this.modal.removeAttribute('aria-hidden');
    this.modal.classList.remove('pointer-events-none');
    setTimeout(() => {
      this.modal.classList.remove('scale-95', 'opacity-0');
      this.modal.classList.add('scale-100', 'opacity-100');
    }, 10);
    
    this.state.isOpen = true;
    // 复用同一个实例时（新增用户、批量删除这些弹窗都是复用的），把上一轮的
    // 提交状态清干净：否则上次若在请求中途被关掉，这次一打开按钮就是禁用的。
    this.state.pending = null;
    this.setBusy(false);
    
    if (typeof this.config.onOpen === 'function') this.config.onOpen(this);
    this.deactivateDialog = activateDialog(this.modal, { labelId: this.titleEl.id, close: () => this.close() });
  }

  close() {
    if (!this.state.isOpen) return;
    
    this.deactivateDialog?.();
    this.deactivateDialog = null;
    this.modal.inert = true;
    this.modal.removeAttribute('role');
    this.modal.removeAttribute('aria-modal');
    this.modal.setAttribute('aria-hidden', 'true');
    if (this.config.mask) {
      this.mask.classList.remove('opacity-100');
      this.mask.classList.add('opacity-0');
      this.closeMaskTimer = setTimeout(() => {
        this.mask.classList.add('pointer-events-none');
        this.mask.remove();
      }, 300);
    }
    
    this.modal.classList.remove('scale-100', 'opacity-100');
    this.modal.classList.add('scale-95', 'opacity-0');
    this.closeModalTimer = setTimeout(() => {
      this.modal.classList.add('pointer-events-none');
      this.modal.remove();
      // 通知外部「已关闭」必须等动画结束。
      // 之前是在这里同步回调，父组件立刻 v-if=false，Vue 卸载时把内容节点带走，
      // 而 300ms 的淡出还在跑 —— 用户看到一个空壳在慢慢消失，就是那个「闪一下」。
      if (typeof this.config.onClose === 'function') this.config.onClose(this);
    }, 300);

    this.state.isOpen = false;

    // 需要立即响应的场景（比如清空当前预览图引用）用这个，不参与动画
    if (typeof this.config.onCloseStart === 'function') this.config.onCloseStart(this);
    this.modal.classList.add('pointer-events-none');
    this.mask.classList.add('pointer-events-none');
  }

  update(options) {
    if (options.title) {
      this.config.title = options.title;
      this.titleEl.textContent = options.title;
    }
    if (options.subtitle !== undefined && this.subtitleEl) {
      this.config.subtitle = options.subtitle;
      this.subtitleEl.textContent = options.subtitle;
    }
    if (options.content && this.config.type !== 'form' && !this.config.contentEl) {
      this.config.content = options.content;
      this.content.innerHTML = options.content;
    }
    if (options.buttons) {
      this.config.buttons = options.buttons;
      if (this.footer) this.renderButtons();
    }
    if (options.formFields && this.config.type === 'form') {
      this.config.formFields = options.formFields;
      this.renderFormContent();
    }
  }

  appendFormFields(newFields = [], keepFieldNames = []) {
    if (this.config.type !== 'form') return;
    
    const keepFields = this.config.formFields.filter(f => keepFieldNames.includes(f.name));
    
    newFields.forEach(field => {
      if (this.state.formData[field.name] === undefined || this.state.formData[field.name] === '') {
        this.state.formData[field.name] = field.defaultValue ?? field.value ?? '';
      }
    });

    const filledNewFields = newFields.map(field => ({
      ...field,
      defaultValue: this.state.formData[field.name] ?? field.defaultValue ?? field.value ?? ''
    }));

    this.update({ formFields: [...keepFields, ...filledNewFields] });
  }

  destroy() {
    if (this.maskClickHandler) {
      this.mask.removeEventListener('click', this.maskClickHandler);
    }
    // 已被销毁就不要再走一遍关闭流程，否则 onClose 会在组件卸载后再 emit 一次
    if (this.config.onClose) this.config.onClose = null;
    this.close();
    setTimeout(() => {
      if (this.mask && this.mask.parentNode) this.mask.parentNode.removeChild(this.mask);
      if (this.modal && this.modal.parentNode) this.modal.parentNode.removeChild(this.modal);
    }, 300);
  }
}

window.PopupModal = PopupModal;

window.showAlert = function(content, title = '提示', callback) {
  const modal = new PopupModal({
    title, content, type: 'default',
    buttons: [{
      text: '确定', type: 'primary',
      callback: (modal) => { modal.close(); if (typeof callback === 'function') callback(); }
    }]
  });
  modal.open();
  return modal;
};

window.showConfirm = function(content, title = '确认', confirmCallback, cancelCallback) {
  const modal = new PopupModal({
    title, content, type: 'confirm',
    buttons: [
      { text: '取消', type: 'default', callback: (modal) => { modal.close(); if (typeof cancelCallback === 'function') cancelCallback(); } },
      { text: '确认', type: 'primary', callback: (modal) => { modal.close(); if (typeof confirmCallback === 'function') confirmCallback(); } }
    ]
  });
  modal.open();
  return modal;
};

window.showFormModal = function(options) {
  const modal = new PopupModal({ type: 'form', ...options });
  modal.open();
  return modal;
};

export default PopupModal;