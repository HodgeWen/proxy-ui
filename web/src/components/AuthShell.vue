<!-- 认证外壳：环境光、代理路由图与玻璃表单面板，登录 / 首次设置共用。
     背景只动画 transform / opacity；面板玻璃在无 backdrop-filter 或减少透明材质时回退为实色。 -->
<script setup lang="ts">
import { useId } from 'vue'

import BrandLogo from './BrandLogo.vue'
import { t } from '../i18n'

defineProps<{
  title: string
  description: string
}>()

const titleId = useId()
</script>

<template>
  <main class="auth-shell">
    <div class="auth-shell__scene" aria-hidden="true">
      <span class="auth-shell__blob auth-shell__blob--primary"></span>
      <span class="auth-shell__blob auth-shell__blob--info"></span>
      <span class="auth-shell__blob auth-shell__blob--success"></span>
      <span class="auth-shell__grid"></span>
      <span class="auth-shell__noise"></span>
    </div>

    <div class="auth-shell__layout">
      <section class="auth-shell__intro">
        <BrandLogo :size="44" />
        <p class="auth-shell__tagline">
          {{ t('让每一条连接，') }}<br />
          <span class="auth-shell__tagline-accent">{{ t('走你画的路') }}</span>
        </p>
        <p class="auth-shell__meta">{{ t('自托管 · 单管理员 · 内置内核') }}</p>

        <svg
          class="auth-shell__route"
          viewBox="0 0 520 260"
          fill="none"
          aria-hidden="true"
          focusable="false"
        >
          <!-- 底层宽描边充当柔光，避免用 SVG filter 增加合成成本 -->
          <g class="auth-shell__route-glow">
            <path d="M54 190C132 190 168 142 240 132" />
            <path d="M276 122C344 108 380 78 438 72" />
            <path d="M276 138C344 152 380 190 438 196" />
          </g>
          <g class="auth-shell__route-line">
            <path d="M54 190C132 190 168 142 240 132" />
            <path d="M276 122C344 108 380 78 438 72" />
            <path d="M276 138C344 152 380 190 438 196" />
          </g>

          <g class="auth-shell__node auth-shell__node--entry">
            <circle cx="54" cy="190" r="7.5" />
            <circle class="auth-shell__node-core" cx="54" cy="190" r="2.5" />
          </g>
          <g class="auth-shell__node auth-shell__node--hub">
            <circle class="auth-shell__hub-ring" cx="258" cy="130" r="14" />
            <circle class="auth-shell__hub-ring auth-shell__hub-ring--delay" cx="258" cy="130" r="14" />
            <circle cx="258" cy="130" r="14" />
            <circle class="auth-shell__node-core" cx="258" cy="130" r="4.2" />
          </g>
          <g class="auth-shell__node auth-shell__node--exit">
            <circle cx="452" cy="72" r="8.5" />
            <circle class="auth-shell__node-core" cx="452" cy="72" r="2.8" />
          </g>
          <g class="auth-shell__node auth-shell__node--exit">
            <circle cx="452" cy="196" r="8.5" />
            <circle class="auth-shell__node-core" cx="452" cy="196" r="2.8" />
          </g>

          <!-- cx/cy 归零，位置全部交给 offset-path（坐标系与 viewBox 一致） -->
          <circle class="auth-shell__spark auth-shell__spark--a" cx="0" cy="0" r="2.6" />
          <circle class="auth-shell__spark auth-shell__spark--b" cx="0" cy="0" r="2.2" />
          <circle class="auth-shell__spark auth-shell__spark--c" cx="0" cy="0" r="2.4" />
        </svg>
      </section>

      <section class="auth-shell__panel" :aria-labelledby="titleId">
        <header>
          <h1 :id="titleId" class="auth-shell__title">{{ title }}</h1>
          <p class="auth-shell__desc">{{ description }}</p>
        </header>
        <div class="auth-shell__body">
          <slot />
        </div>
      </section>
    </div>
  </main>
</template>

<style scoped>
.auth-shell {
  position: relative;
  display: flex;
  align-items: flex-start;
  justify-content: flex-start;
  min-height: 100vh;
  min-height: 100dvh;
  padding: clamp(24px, 5vh, 64px) clamp(20px, 5vw, 72px);
  overflow-x: clip;
  background-color: var(--u-bg-color-bottom);
  color: var(--u-text-color-main);
  isolation: isolate;
}

/* ---------- 背景氛围：固定层，滚动时保持连续；只保留低透明度主题色光斑 ---------- */
.auth-shell__scene {
  position: fixed;
  inset: 0;
  z-index: 0;
  overflow: hidden;
  pointer-events: none;
  background-image: radial-gradient(
    120% 80% at 50% -10%,
    rgba(var(--u-bg-color-top-rgb), 0.3),
    transparent 62%
  );
  contain: layout paint;
}

.auth-shell__blob {
  position: absolute;
  display: block;
  border-radius: 50%;
  opacity: 0.9;
  will-change: transform;
  animation: auth-drift 36s ease-in-out infinite alternate;
}

.auth-shell__blob--primary {
  top: -30vmax;
  left: -18vmax;
  width: 54vmax;
  height: 54vmax;
  background: radial-gradient(
    circle,
    rgba(var(--u-color-primary-rgb), 0.38),
    rgba(var(--u-color-primary-rgb), 0.14) 46%,
    transparent 70%
  );
  animation-duration: 34s;
}

.auth-shell__blob--info {
  top: 4vmax;
  right: -26vmax;
  width: 58vmax;
  height: 58vmax;
  background: radial-gradient(
    circle,
    rgba(var(--u-color-info-rgb), 0.28),
    rgba(var(--u-color-info-rgb), 0.1) 48%,
    transparent 72%
  );
  animation-duration: 44s;
  animation-delay: -12s;
}

.auth-shell__blob--success {
  bottom: -34vmax;
  left: 16vw;
  width: 50vmax;
  height: 50vmax;
  background: radial-gradient(
    circle,
    rgba(var(--u-color-success-rgb), 0.2),
    rgba(var(--u-color-success-rgb), 0.07) 48%,
    transparent 72%
  );
  animation-duration: 40s;
  animation-delay: -24s;
}

/* 极淡网格：中心可见、边缘径向淡出，给光斑一点空间刻度 */
.auth-shell__grid {
  position: absolute;
  inset: 0;
  background-image:
    linear-gradient(rgba(var(--u-text-color-title-rgb), 0.045) 1px, transparent 1px),
    linear-gradient(90deg, rgba(var(--u-text-color-title-rgb), 0.045) 1px, transparent 1px);
  background-size: 46px 46px;
  -webkit-mask-image: radial-gradient(ellipse 72% 68% at 46% 42%, #000 10%, transparent 78%);
  mask-image: radial-gradient(ellipse 72% 68% at 46% 42%, #000 10%, transparent 78%);
}

/* 细噪点：内联 SVG 平铺，固定像素尺寸，只栅格化一次 */
.auth-shell__noise {
  position: absolute;
  inset: 0;
  opacity: 0.035;
  background-image: url("data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' width='140' height='140'%3E%3Cfilter id='n'%3E%3CfeTurbulence type='fractalNoise' baseFrequency='.85' numOctaves='2' stitchTiles='stitch'/%3E%3C/filter%3E%3Crect width='140' height='140' filter='url(%23n)' opacity='.5'/%3E%3C/svg%3E");
  background-size: 140px 140px;
}

@keyframes auth-drift {
  0% {
    transform: translate3d(0, 0, 0) scale(1);
  }
  55% {
    transform: translate3d(3vw, 4vh, 0) scale(1.08);
  }
  100% {
    transform: translate3d(-2vw, 7vh, 0) scale(0.96);
  }
}

/* ---------- 布局 ---------- */
.auth-shell__layout {
  position: relative;
  z-index: 1;
  display: grid;
  grid-template-columns: minmax(0, 1fr) minmax(0, 440px);
  align-items: center;
  gap: clamp(48px, 8vw, 112px);
  width: min(1160px, 100%);
  /* auto 边距实现安全居中：内容高于视口时归零，从顶部开始滚动而不裁掉品牌区 */
  margin: auto;
}

.auth-shell__intro {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  max-width: 560px;
  color: var(--u-text-color-title);
  animation: auth-fade-in 0.7s cubic-bezier(0.33, 1, 0.68, 1) both;
}

.auth-shell__tagline {
  margin: 34px 0 0;
  color: var(--u-text-color-title);
  font-family: var(--u-font-family-display, var(--u-font-family));
  font-size: clamp(30px, 3.4vw, 46px);
  font-weight: var(--u-font-weight-title, 650);
  letter-spacing: -0.035em;
  line-height: 1.16;
}

.auth-shell__tagline-accent {
  color: var(--u-color-primary);
  background-image: linear-gradient(
    96deg,
    var(--u-color-primary),
    var(--u-color-info) 78%,
    var(--u-color-success)
  );
  background-clip: text;
  -webkit-background-clip: text;
  -webkit-text-fill-color: transparent;
}

.auth-shell__meta {
  margin: 16px 0 0;
  color: var(--u-text-color-second);
  font-size: 12px;
  letter-spacing: 0.14em;
  line-height: 1.6;
}

/* ---------- 路由图：静态线条 + 3 个沿路径移动的光点 ---------- */
.auth-shell__route {
  display: block;
  width: min(100%, 500px);
  margin-top: clamp(34px, 6vh, 62px);
  overflow: visible;
}

.auth-shell__route-glow path {
  stroke: rgba(var(--u-color-primary-rgb), 0.08);
  stroke-width: 8;
  stroke-linecap: round;
}

.auth-shell__route-line path {
  stroke: rgba(var(--u-color-primary-rgb), 0.36);
  stroke-width: 1.3;
  stroke-linecap: round;
}

.auth-shell__node circle {
  fill: rgba(var(--u-color-primary-rgb), 0.1);
  stroke: rgba(var(--u-color-primary-rgb), 0.45);
  stroke-width: 1;
}

.auth-shell__node--hub circle {
  fill: rgba(var(--u-color-info-rgb), 0.12);
  stroke: rgba(var(--u-color-info-rgb), 0.5);
}

.auth-shell__node--exit circle {
  fill: rgba(var(--u-color-success-rgb), 0.09);
  stroke: rgba(var(--u-color-success-rgb), 0.4);
}

.auth-shell__node .auth-shell__node-core {
  fill: var(--u-color-primary);
  stroke: none;
}

.auth-shell__node--hub .auth-shell__node-core {
  fill: var(--u-color-info);
}

.auth-shell__node--exit .auth-shell__node-core {
  fill: var(--u-color-success);
}

/* 中心节点的信号脉冲：同样只动 transform / opacity */
.auth-shell__hub-ring {
  fill: none !important;
  stroke: rgba(var(--u-color-info-rgb), 0.55);
  transform-box: fill-box;
  transform-origin: center;
  animation: auth-pulse 5.6s ease-out infinite;
}

.auth-shell__hub-ring--delay {
  animation-delay: -2.8s;
}

@keyframes auth-pulse {
  0% {
    transform: scale(0.8);
    opacity: 0.7;
  }
  70%,
  100% {
    transform: scale(2.1);
    opacity: 0;
  }
}

.auth-shell__spark {
  fill: var(--u-color-primary);
  opacity: 0.75;
  offset-rotate: 0deg;
  animation: auth-route 9s linear infinite;
}

.auth-shell__spark--a {
  offset-path: path('M54 190C132 190 168 142 240 132');
}

.auth-shell__spark--b {
  fill: var(--u-color-info);
  offset-path: path('M276 122C344 108 380 78 438 72');
  animation-duration: 11s;
  animation-delay: -4s;
}

.auth-shell__spark--c {
  fill: var(--u-color-success);
  offset-path: path('M276 138C344 152 380 190 438 196');
  animation-duration: 10s;
  animation-delay: -7s;
}

@keyframes auth-route {
  from {
    offset-distance: 0%;
  }
  to {
    offset-distance: 100%;
  }
}

@supports not (offset-path: path('M0 0')) {
  .auth-shell__spark {
    display: none;
  }
}

/* ---------- 玻璃面板 ---------- */
.auth-shell__panel {
  position: relative;
  display: flex;
  flex-direction: column;
  gap: 26px;
  width: 100%;
  max-width: 440px;
  justify-self: end;
  padding: clamp(26px, 3.2vw, 36px);
  border: 1px solid var(--u-border-color);
  border-radius: 22px;
  background-color: rgba(var(--u-bg-color-top-rgb), 0.72);
  background-image:
    radial-gradient(120% 90% at 100% 0%, rgba(var(--u-color-primary-rgb), 0.09), transparent 58%),
    linear-gradient(180deg, rgba(var(--u-text-color-white-rgb), 0.05), transparent 32%);
  box-shadow:
    inset 0 1px 0 rgba(var(--u-text-color-white-rgb), 0.35),
    0 28px 80px -36px rgba(var(--u-bg-color-black-rgb), 0.45),
    0 2px 10px rgba(var(--u-bg-color-black-rgb), 0.06);
  -webkit-backdrop-filter: blur(26px) saturate(160%);
  backdrop-filter: blur(26px) saturate(160%);
  animation: auth-panel-in 0.6s cubic-bezier(0.22, 1, 0.36, 1) both;
}

/* 顶部主题色细线：给玻璃面板一个明确的品牌光边 */
.auth-shell__panel::before {
  content: '';
  position: absolute;
  inset: 0 13% auto;
  height: 1px;
  background: linear-gradient(
    90deg,
    transparent,
    rgba(var(--u-color-primary-rgb), 0.85),
    rgba(var(--u-color-info-rgb), 0.55),
    transparent
  );
  pointer-events: none;
}

.auth-shell__title {
  margin: 0;
  color: var(--u-text-color-title);
  font-size: clamp(21px, 2vw, 24px);
  font-weight: var(--u-font-weight-title, 650);
  letter-spacing: -0.02em;
  line-height: 1.3;
}

.auth-shell__desc {
  margin: 8px 0 0;
  color: var(--u-text-color-second);
  font-size: 13px;
  line-height: 1.65;
}

.auth-shell__body {
  display: flex;
  flex-direction: column;
  gap: 18px;
}

@keyframes auth-panel-in {
  from {
    opacity: 0;
    transform: translateY(14px);
  }
  to {
    opacity: 1;
    transform: translateY(0);
  }
}

@keyframes auth-fade-in {
  from {
    opacity: 0;
    transform: translateY(8px);
  }
  to {
    opacity: 1;
    transform: translateY(0);
  }
}

/* ---------- 回退：不支持毛玻璃 / 用户要求减少透明材质 ---------- */
@supports not ((backdrop-filter: blur(1px)) or (-webkit-backdrop-filter: blur(1px))) {
  .auth-shell__panel {
    background-color: var(--u-bg-color-top);
    -webkit-backdrop-filter: none;
    backdrop-filter: none;
  }
}

@media (prefers-reduced-transparency: reduce) {
  .auth-shell__panel {
    background-color: var(--u-bg-color-top);
    background-image: none;
    -webkit-backdrop-filter: none;
    backdrop-filter: none;
  }
}

/* ---------- 中屏以下：单列居中，隐藏路由图保留氛围 ---------- */
@media (max-width: 960px) {
  .auth-shell {
    padding-block: clamp(32px, 6vh, 56px);
  }

  .auth-shell__layout {
    grid-template-columns: minmax(0, 440px);
    justify-content: center;
    gap: clamp(24px, 4vh, 36px);
  }

  .auth-shell__intro {
    align-items: center;
    max-width: none;
    text-align: center;
  }

  .auth-shell__tagline {
    margin-top: 24px;
    font-size: clamp(26px, 5vw, 34px);
  }

  .auth-shell__meta {
    margin-top: 12px;
  }

  .auth-shell__route {
    display: none;
  }

  .auth-shell__panel {
    justify-self: center;
  }
}

@media (max-width: 480px) {
  .auth-shell {
    padding-inline: 16px;
  }

  .auth-shell__tagline {
    font-size: 25px;
  }

  .auth-shell__panel {
    padding: 24px 20px;
    border-radius: 20px;
  }
}

/* ---------- 减少动态效果：所有动画停止，保留静态构图 ---------- */
@media (prefers-reduced-motion: reduce) {
  .auth-shell__blob {
    will-change: auto;
  }

  .auth-shell__blob,
  .auth-shell__spark,
  .auth-shell__hub-ring,
  .auth-shell__intro,
  .auth-shell__panel {
    animation: none;
  }

  .auth-shell__intro,
  .auth-shell__panel {
    opacity: 1;
    transform: none;
  }
}

/* 强制配色模式下背景裁切不可见，回落为系统文本色 */
@media (forced-colors: active) {
  .auth-shell__tagline-accent {
    color: CanvasText;
    background-image: none;
    -webkit-text-fill-color: currentColor;
  }
}
</style>
