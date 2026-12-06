import React, { Suspense, lazy } from 'react';
import { BrowserRouter, Routes, Route, Navigate, useLocation, useNavigate } from 'react-router-dom';
import { Result, Button } from 'antd';
import MainLayout from './layouts/MainLayout';
import Login from './pages/Login';
import { useAuthStore } from './store/auth';
import { useGlobalMouseTracker } from './hooks/useGlobalMouseTracker';
import { pageRoutes } from './utils/navigation';

// 路由级代码分割：登录页首屏直载，其余按需加载（配合 vite manualChunks vendor 分包）
const Dashboard = lazy(() => import('./pages/Dashboard'));
const HostList = lazy(() => import('./pages/HostList'));
const HostDetail = lazy(() => import('./pages/HostDetail'));
const Monitor = lazy(() => import('./pages/Monitor'));
const Tasks = lazy(() => import('./pages/Tasks'));
const TaskDetail = lazy(() => import('./pages/TaskDetail'));
const Tenants = lazy(() => import('./pages/Tenants'));
const Users = lazy(() => import('./pages/Users'));
const Alerts = lazy(() => import('./pages/Alerts'));
const AlertRules = lazy(() => import('./pages/AlertRules'));
const AgentTokens = lazy(() => import('./pages/AgentTokens'));
const AuditLogs = lazy(() => import('./pages/AuditLogs'));
const Settings = lazy(() => import('./pages/Settings'));
const NotFound = lazy(() => import('./pages/NotFound'));
const AIChat = lazy(() => import('./pages/AIChat'));
const LLMConfig = lazy(() => import('./pages/LLMConfig'));
const Probes = lazy(() => import('./pages/Probes'));
const BackupProbes = lazy(() => import('./pages/BackupProbes'));
const CronJobs = lazy(() => import('./pages/CronJobs'));
const AssetInventory = lazy(() => import('./pages/AssetInventory'));
const Plugins = lazy(() => import('./pages/Plugins'));
const NodeManagement = lazy(() => import('./pages/NodeManagement'));
const Security = lazy(() => import('./pages/Security'));

const pages = {
  '/dashboard': Dashboard,
  '/hosts': HostList,
  '/hosts/:uuid': HostDetail,
  '/hosts/:uuid/assets': AssetInventory,
  '/monitor': Monitor,
  '/tasks': Tasks,
  '/tasks/:id': TaskDetail,
  '/alerts': Alerts,
  '/alert-rules': AlertRules,
  '/agent-tokens': AgentTokens,
  '/audit-logs': AuditLogs,
  '/tenants': Tenants,
  '/users': Users,
  '/settings': Settings,
  '/ai-chat': AIChat,
  '/llm-config': LLMConfig,
  '/probes': Probes,
  '/backup-probes': BackupProbes,
  '/cron-jobs': CronJobs,
  '/plugins': Plugins,
  '/cluster-nodes': NodeManagement,
  '/security': Security,
};

function RequireAuth({ children }) {
  const token = useAuthStore((s) => s.token);
  const location = useLocation();
  if (!token) return <Navigate to="/login" state={{ from: location }} replace />;
  return children;
}

function RequireAdmin({ children }) {
  const user = useAuthStore((s) => s.user);
  const navigate = useNavigate();
  if (user?.role !== 'admin') {
    return (
      <Result
        status="403"
        title="暂无访问权限"
        subTitle="此页面仅对管理员开放，请联系管理员。"
        extra={<Button type="primary" onClick={() => navigate('/dashboard')}>返回仪表盘</Button>}
      />
    );
  }
  return children;
}

export default function App() {
  useGlobalMouseTracker();

  return (
    <BrowserRouter>
      <Routes>
        <Route path="/login" element={<Login />} />
        <Route
          path="/"
          element={
            <RequireAuth>
              <MainLayout />
            </RequireAuth>
          }
        >
          <Route index element={<Navigate to="/dashboard" replace />} />
          {pageRoutes.map(({ path, adminOnly }) => {
            const Page = pages[path];
            return (
              <Route
                key={path}
                path={path.slice(1)}
                element={adminOnly ? <RequireAdmin><Page /></RequireAdmin> : <Page />}
              />
            );
          })}
        </Route>
        <Route path="*" element={<Suspense fallback={<div role="status">正在加载页面…</div>}><NotFound /></Suspense>} />
      </Routes>
    </BrowserRouter>
  );
}
