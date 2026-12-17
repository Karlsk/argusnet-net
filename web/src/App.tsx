import { BrowserRouter, Routes, Route, Navigate } from 'react-router-dom';
import AppLayout from './components/Layout/AppLayout';
import AuthRoute from './components/Auth/AuthRoute';
import Dashboard from './pages/Dashboard';
import Topology from './pages/Topology';
import Snapshots from './pages/Snapshots';
import Sync from './pages/Sync';
import Incidents from './pages/Incidents';
import AlertFilter from './pages/AlertFilter';
import AlertDedup from './pages/AlertDedup';
import AlertCorrelation from './pages/AlertCorrelation';
import AlertSimulator from './pages/AlertSimulator';
import AlertFeed from './pages/AlertFeed';
import Providers from './pages/Providers';
import Settings from './pages/Settings';
import Users from './pages/Users';
import DeviceAssets from './pages/DeviceAssets';
import BastionAudit from './pages/BastionAudit';
import Login from './pages/Login';
import OAuthCallback from './pages/OAuthCallback';

import ScreenDashboard from './pages/ScreenDashboard';

export default function App() {
  return (
    <BrowserRouter>
      <Routes>
        {/* 公开认证路由 */}
        <Route path="/login" element={<Login />} />
        <Route path="/oauth/callback" element={<OAuthCallback />} />

        {/* 鉴权保护的应用主路由 */}
        <Route element={<AuthRoute />}>
          {/* 大屏独立全屏视图 */}
          <Route path="/screen" element={<ScreenDashboard />} />

          <Route element={<AppLayout />}>
            <Route path="/" element={<Dashboard />} />
            <Route path="/topology" element={<Topology />} />
            <Route path="/incidents" element={<Incidents />} />
            <Route path="/alerts" element={<Navigate to="/alerts/feed" replace />} />
            <Route path="/alerts/feed" element={<AlertFeed />} />
            <Route path="/alerts/filter" element={<AlertFilter />} />
            <Route path="/alerts/dedup" element={<AlertDedup />} />
            <Route path="/alerts/correlation" element={<AlertCorrelation />} />
            <Route path="/alerts/simulator" element={<AlertSimulator />} />
            <Route path="/providers" element={<Providers />} />
            <Route path="/snapshots" element={<Snapshots />} />
            <Route path="/sync" element={<Sync />} />
            <Route path="/cmdb/devices" element={<DeviceAssets />} />
            <Route path="/bastion" element={<BastionAudit />} />
            <Route path="/users" element={<Users />} />
            <Route path="/settings" element={<Settings />} />
          </Route>
        </Route>
      </Routes>
    </BrowserRouter>
  );
}
