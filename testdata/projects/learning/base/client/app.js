import { question } from "/shared/lesson.js"

const form = document.querySelector("form")
const next = document.querySelector("#next")
const result = document.querySelector("[role=status]")
const content = document.querySelector("#lesson")

async function post(path, data) {
  return fetch(path, { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(data) })
}

async function load() {
  const response = await fetch("/api/me")
  if (!response.ok) return
  const user = await response.json()
  const progress = await (await fetch("/api/progress")).json()
  document.querySelector("#identity").textContent = user.student
  document.querySelector("#question").textContent = question(user.lesson)
  next.disabled = !progress.unlocked
  form.hidden = false
}

for (const button of document.querySelectorAll("[data-student]")) {
  button.onclick = async () => {
    const response = await post("/login", { student: button.dataset.student })
    if (response.ok) location.reload()
  }
}

form.onsubmit = async event => {
  event.preventDefault()
  const response = await post("/api/lessons/1/attempts", { answer: form.elements.answer.value })
  if (!response.ok) return
  const attempt = await response.json()
  result.dataset.attempt = attempt.attempt
  result.textContent = attempt.passed ? "Верно" : "Неверно"
}

next.onclick = async () => {
  const response = await fetch("/api/lessons/2")
  content.textContent = response.ok ? question((await response.json()).lesson) : "Урок закрыт"
}

await load()
