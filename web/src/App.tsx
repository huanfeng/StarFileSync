import { BrowserRouter, Navigate, Route, Routes } from 'react-router-dom'
import { AppShell } from './components/AppShell'
import { Login, Setup } from './pages/Auth'
import { Storage } from './pages/Storage'
import { Notify } from './pages/Notify'
import { Overview } from './pages/Overview'
import { Repos } from './pages/Repos'
import { RepoDetail } from './pages/repos/RepoDetail'
import { BrowseRedirect } from './pages/repos/BrowseRedirect'
import { Settings } from './pages/Settings'
import { Runs } from './pages/Runs'
import { TaskEdit } from './pages/tasks/TaskEdit'
import { TaskList } from './pages/tasks/TaskList'
import { TrashPage } from './pages/tasks/TrashPage'
import { TaskWizard } from './pages/tasks/TaskWizard'

export default function App() {
  return (
    <BrowserRouter>
      <Routes>
        <Route path="/login" element={<Login />} />
        <Route path="/setup" element={<Setup />} />
        <Route element={<AppShell />}>
          <Route index element={<Overview />} />
          <Route path="tasks" element={<TaskList />} />
          <Route path="tasks/new" element={<TaskWizard />} />
          <Route path="tasks/:id" element={<TaskEdit />} />
          <Route path="tasks/:id/trash" element={<TrashPage />} />
          <Route path="browse" element={<BrowseRedirect />} />
          <Route path="runs" element={<Runs />} />
          <Route path="storage" element={<Storage />} />
          <Route path="repos" element={<Repos />} />
          <Route path="repos/:id" element={<RepoDetail />} />
          <Route path="settings" element={<Settings />} />
          <Route path="notify" element={<Notify />} />
          <Route path="endpoints" element={<Navigate to="/storage" replace />} />
        </Route>
      </Routes>
    </BrowserRouter>
  )
}
