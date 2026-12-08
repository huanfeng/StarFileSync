import { BrowserRouter, Route, Routes } from 'react-router-dom'
import { Layout } from './components/Layout'
import { Login, Setup } from './pages/Auth'
import { Endpoints } from './pages/Endpoints'
import { Placeholder } from './pages/Placeholder'
import { Repos } from './pages/Repos'
import { Tasks } from './pages/Tasks'

export default function App() {
  return (
    <BrowserRouter>
      <Routes>
        <Route path="/login" element={<Login />} />
        <Route path="/setup" element={<Setup />} />
        <Route element={<Layout />}>
          <Route index element={<Placeholder title="概览" />} />
          <Route path="tasks" element={<Tasks />} />
          <Route path="repos" element={<Repos />} />
          <Route path="endpoints" element={<Endpoints />} />
          <Route path="runs" element={<Placeholder title="运行记录" />} />
          <Route path="browse" element={<Placeholder title="浏览" />} />
        </Route>
      </Routes>
    </BrowserRouter>
  )
}
