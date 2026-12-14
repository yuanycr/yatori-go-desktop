import React from 'react'
import ReactDOM from 'react-dom/client'
import App from './App'
import { normalizeTheme } from './lib/theme'
import './index.css'

document.documentElement.dataset.theme = normalizeTheme(localStorage.getItem('yatori-theme'))

ReactDOM.createRoot(document.getElementById('root')!).render(
  <React.StrictMode>
    <App />
  </React.StrictMode>
)
