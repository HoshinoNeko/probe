import { createRouter, createWebHistory } from 'vue-router'
import AdminView from './views/AdminView.vue'
import DashboardView from './views/DashboardView.vue'
import LoginView from './views/LoginView.vue'

export const router = createRouter({
  history: createWebHistory(),
  routes: [
    { path: '/', component: DashboardView },
    { path: '/login', component: LoginView },
    { path: '/admin', component: AdminView },
    { path: '/:pathMatch(.*)*', redirect: '/' }
  ]
})
